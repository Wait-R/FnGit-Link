package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"fngitlink/internal/link"
)

const blobLimit = int64(2 << 30)
const lfsMime = "application/vnd.git-lfs+json"

var objectID = regexp.MustCompile("^[a-f0-9]{64}$")
var localHelper = regexp.MustCompile("^127[.]0[.]0[.]1:[0-9]{1,5}$")

type attachment struct {
	UploadKey    string `json:",omitempty"`
	Name, SHA256 string
	Size         int64
}

func blobName(dir, kind, oid string) string {
	return filepath.Join(dir, "fngit-"+kind, oid[:2], oid)
}

// Data never uses client-supplied filenames. Publish by digest only after a
// complete write. Failed, cancelled and mismatched uploads leave no object.
func saveBlob(dir, kind string, r io.Reader, want string, size int64) (attachment, error) {
	return saveBlobChecked(dir, kind, r, want, size, nil)
}

func saveBlobChecked(dir, kind string, r io.Reader, want string, size int64, verify func() bool) (attachment, error) {
	var a attachment
	if size > blobLimit {
		return a, errors.New("文件不能超过 2 GiB")
	}
	f, e := os.CreateTemp(dir, ".incoming-")
	if e != nil {
		return a, e
	}
	defer os.Remove(f.Name())
	sum := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, sum), io.LimitReader(r, blobLimit+1))
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	a.Size = n
	a.SHA256 = hex.EncodeToString(sum.Sum(nil))
	if e != nil || n > blobLimit || size >= 0 && size != n || want != "" && a.SHA256 != want {
		return a, errors.New("文件过大、上传中断或校验失败")
	}
	if verify != nil && !verify() {
		return a, errors.New("写入权限已失效")
	}
	target := blobName(dir, kind, a.SHA256)
	if e = os.MkdirAll(filepath.Dir(target), 0700); e != nil {
		return a, e
	}
	if e = os.Rename(f.Name(), target); e != nil {
		if st, err := os.Stat(target); err == nil && st.Size() == n {
			return a, nil
		}
	}
	return a, e
}
func sendBlob(w http.ResponseWriter, r *http.Request, path, name, digest string) {
	f, e := os.Open(path)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", "\""+digest+"\"")
	http.ServeContent(w, r, name, st.ModTime(), f)
}
func validAsset(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 180 && strings.TrimSpace(name) == name && !strings.ContainsAny(name, "/\\:\x00\r\n")
}
func (g *Gateway) asset(w http.ResponseWriter, r *http.Request, uid string) {
	g.assetBody(w, r, uid, nil)
}
func (g *Gateway) assetBody(w http.ResponseWriter, r *http.Request, uid string, completed *attachment) {
	q := r.URL.Query()
	name, tag, file := q.Get("name"), q.Get("tag"), q.Get("file")
	owner := scope(r, uid)
	if owner == "" || !link.ValidName(name) || !validAsset(file) {
		problem(w, 400, "名称无效")
		return
	}
	write := r.Method == "POST"
	if !write && r.Method != "GET" && r.Method != "HEAD" {
		problem(w, 405, "方法不支持")
		return
	}
	if write {
		if _, ok := pageOrigin(r); !ok || uid != owner {
			problem(w, 403, "仅所有者可以管理附件")
			return
		}
	}
	dir := filepath.Join(g.root, owner, name+".git")
	// Keep the network transfer out of the repository write lock. Re-check
	// permission and the release under the lock before publishing metadata.
	lookup := func() ([]release, int) {
		m, e := readInfo(dir)
		if e != nil || m.State == "trash" || roleFor(dir, owner, uid) == "" || write && m.State != "active" {
			return nil, -1
		}
		rows, e := releases(dir)
		if e != nil {
			return nil, -1
		}
		for i := range rows {
			if rows[i].Tag == tag {
				return rows, i
			}
		}
		return nil, -1
	}
	unlock := g.lockRepo(owner, name, false)
	rows, i := lookup()
	unlock()
	if i < 0 {
		problem(w, 404, "未找到可用的发布版本")
		return
	}
	var found *attachment
	for j := range rows[i].Assets {
		if rows[i].Assets[j].Name == file {
			found = &rows[i].Assets[j]
		}
	}
	if !write {
		if found == nil || !objectID.MatchString(found.SHA256) {
			http.NotFound(w, r)
			return
		}
		// Old links without a digest still work. Pin new links to the content
		// displayed on the release page, even if a filename is reused.
		if q.Has("digest") && q.Get("digest") != found.SHA256 {
			problem(w, http.StatusPreconditionFailed, "此附件已被替换，请返回发布页获取新链接")
			return
		}
		sendBlob(g.pace.Bulk(w, r), r, blobName(dir, "assets", found.SHA256), file, found.SHA256)
		return
	}
	remove := q.Get("remove") == "1"
	if found != nil && !remove {
		problem(w, 409, "该版本已有同名附件")
		return
	}
	var item attachment
	if completed != nil {
		item = *completed
		item.Name = file
	} else if !remove {
		var err error
		item, err = saveBlob(dir, "assets", r.Body, "", r.ContentLength)
		if err != nil {
			problem(w, 400, "附件上传失败，请检查文件大小和应用存储")
			return
		}
		item.Name = file
	}
	defer g.lockRepo(owner, name, true)()
	unlockMeta := g.locks.take("meta/"+dir, false, true)
	if unlockMeta == nil {
		problem(w, 409, "正在同步发布记录，请稍后重试")
		return
	}
	defer unlockMeta()
	rows, i = lookup()
	if i < 0 {
		problem(w, 409, "仓库状态已变更")
		return
	}
	files := rows[i].Assets
	if remove {
		index := -1
		for j, f := range files {
			if f.Name == file && f.SHA256 == q.Get("digest") {
				index = j
			}
		}
		if index < 0 {
			problem(w, 409, "附件已变化，请刷新")
			return
		}
		files = append(files[:index], files[index+1:]...)
	} else {
		for _, f := range files {
			if f.Name == file {
				problem(w, 409, "该版本已有同名附件")
				return
			}
		}
		if len(files) >= 100 {
			problem(w, 409, "每个版本最多 100 个附件")
			return
		}
		files = append(files, item)
	}
	rows[i].Assets = files
	if writeReleases(dir, rows) != nil {
		problem(w, 500, "附件记录保存失败")
		return
	}
	jsonReply(w, map[string]bool{"ok": true})
}
func writeReleases(dir string, rows []release) error {
	b, e := json.Marshal(rows)
	if e != nil || len(b) >= 32<<20 {
		return errors.New("发布记录已满")
	}
	return saveJSON(dir, "fngit-releases.json", rows)
}

type lfsObject struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

func lfsReply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", lfsMime)
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
func (g *Gateway) lfs(w http.ResponseWriter, r *http.Request, uid, owner, name, route string) {
	host := r.Header.Get("X-FnGit-Loopback")
	if !localHelper.MatchString(host) || owner == "" {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(g.root, owner, name+".git")
	// Slow LFS streams must not block pushes, metadata updates or revocation.
	unlock := g.lockRepo(owner, name, false)
	role := roleFor(dir, owner, uid)
	m, e := readInfo(dir)
	unlock()
	fail := func(n int, msg string) { lfsReply(w, n, map[string]string{"message": msg}) }
	if e != nil || role == "" || m.State == "trash" {
		fail(404, "repository unavailable")
		return
	}
	mayWrite := canPush(role) && m.State == "active"
	if route == "/info/lfs/locks/verify" {
		fail(501, "LFS locks are not implemented")
		return
	}
	suffix := strings.TrimPrefix(route, "/info/lfs/objects/")
	decode := func(v any) bool { return json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(v) == nil }
	if suffix == "batch" && r.Method == "POST" {
		var batch struct {
			Operation string
			Objects   []lfsObject
		}
		if !decode(&batch) || len(batch.Objects) > 1000 || batch.Operation != "upload" && batch.Operation != "download" {
			fail(400, "invalid batch")
			return
		}
		upload := batch.Operation == "upload"
		if upload && !mayWrite {
			fail(403, "read-only repository")
			return
		}
		result := make([]map[string]any, 0, len(batch.Objects))
		for _, obj := range batch.Objects {
			row := map[string]any{"oid": obj.OID, "size": obj.Size, "authenticated": true}
			result = append(result, row)
			if !objectID.MatchString(obj.OID) || obj.Size < 0 || obj.Size > blobLimit {
				row["error"] = map[string]any{"code": 422, "message": "invalid object or size exceeds 2 GiB"}
				continue
			}
			st, err := os.Stat(blobName(dir, "lfs", obj.OID))
			present := err == nil && st.Mode().IsRegular() && st.Size() == obj.Size
			href := "http://" + host + "/git/" + owner + "/" + name + ".git/info/lfs/objects/" + obj.OID
			if upload && !present {
				row["actions"] = map[string]any{"upload": map[string]string{"href": href}, "verify": map[string]string{"href": href + "/verify"}}
			} else if !upload {
				if !present {
					row["error"] = map[string]any{"code": 404, "message": "object missing"}
				} else {
					row["actions"] = map[string]any{"download": map[string]string{"href": href}}
				}
			}
		}
		lfsReply(w, 200, map[string]any{"transfer": "basic", "objects": result})
		return
	}
	oid, verify := strings.CutSuffix(suffix, "/verify")
	if !objectID.MatchString(oid) {
		fail(404, "invalid object")
		return
	}
	path := blobName(dir, "lfs", oid)
	switch {
	case !verify && (r.Method == "GET" || r.Method == "HEAD"):
		sendBlob(w, r, path, oid, oid)
	case !mayWrite:
		fail(403, "read-only repository")
	case verify && r.Method == "POST":
		var obj lfsObject
		st, err := os.Stat(path)
		if !decode(&obj) || obj.OID != oid || err != nil || st.Size() != obj.Size {
			fail(422, "object verification failed")
			return
		}
		lfsReply(w, 200, map[string]bool{"ok": true})
	case !verify && r.Method == "PUT":
		var releaseLock func()
		defer func() {
			if releaseLock != nil {
				releaseLock()
			}
		}()
		check := func() bool {
			releaseLock = g.lockRepo(owner, name, false)
			info, err := readInfo(dir)
			role := roleFor(dir, owner, uid)
			return err == nil && info.State == "active" && canPush(role)
		}
		if _, err := saveBlobChecked(dir, "lfs", r.Body, oid, r.ContentLength, check); err != nil {
			fail(422, "invalid size or SHA-256")
			return
		}
		w.WriteHeader(200)
	default:
		fail(405, "method not allowed")
	}
}

// Only the name, digest and expected byte length belong in the desktop picker.
func (g *Gateway) releaseFiles(w http.ResponseWriter, r *http.Request, uid string) {
	owner, name := scope(r, uid), r.URL.Query().Get("name")
	if owner == "" || !link.ValidName(name) {
		problem(w, 400, "无效仓库")
		return
	}
	dir := filepath.Join(g.root, owner, name+".git")
	if m, err := readInfo(dir); err != nil || m.State == "trash" || roleFor(dir, owner, uid) == "" {
		problem(w, 404, "仓库不可用")
		return
	}
	rows, e := releases(dir)
	if e != nil {
		problem(w, 500, "读取附件失败")
		return
	}
	type version struct {
		Tag   string
		Files []attachment
	}
	result := []version{}
	for _, row := range rows {
		if len(row.Assets) == 0 {
			continue
		}
		for j := range row.Assets {
			row.Assets[j].UploadKey = ""
		}
		result = append(result, version{row.Tag, row.Assets})
	}
	jsonReply(w, map[string]any{"Releases": result})
}
