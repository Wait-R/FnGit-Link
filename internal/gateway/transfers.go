package gateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fngitlink/internal/link"
)

const partBytes int64 = 4 << 20
const partialFolder = "fngit-partials"

var uploadID = regexp.MustCompile("^[0-9a-f]{32}$")

// A part is private to a repository, release, filename, size and random
// browser session. Neither a filename nor an arbitrary offset is a disk path.
func (g *Gateway) uploadPart(w http.ResponseWriter, r *http.Request, uid string) {
	q := r.URL.Query()
	if _, ok := pageOrigin(r); !ok || r.Method != "POST" || scope(r, uid) != uid {
		problem(w, 403, "只有仓库所有者可以上传附件")
		return
	}
	name, tag, file, op := q.Get("name"), q.Get("tag"), q.Get("file"), q.Get("op")
	size, err := strconv.ParseInt(q.Get("size"), 10, 64)
	if !link.ValidName(name) || !validAsset(file) || !uploadID.MatchString(q.Get("id")) || tag == "" || err != nil || size < 0 || size > blobLimit || q.Has("remove") {
		problem(w, 400, "无效的附件或上传参数")
		return
	}
	dir := filepath.Join(g.root, uid, name+".git")
	key := fingerprint(uid, name, tag, file, q.Get("size"), q.Get("id"))
	folder := filepath.Join(dir, partialFolder)
	path := filepath.Join(folder, key+".part")
	defer g.locks.take("part/"+key, true, false)()
	reply := func(n int64, done bool) { jsonReply(w, map[string]any{"offset": n, "done": done}) }
	m, e := readInfo(dir)
	if e != nil || m.State == "trash" {
		problem(w, 404, "仓库不可用")
		return
	}
	if op == "cancel" {
		if e = os.Remove(path); e != nil && !os.IsNotExist(e) {
			problem(w, 500, "未能清除临时文件")
			return
		}
		reply(0, false)
		return
	}
	if m.State != "active" {
		problem(w, 409, "仓库已停止写入")
		return
	}
	rows, e := releases(dir)
	if e != nil {
		problem(w, 500, "无法读取版本记录")
		return
	}
	exists := false
	for _, row := range rows {
		if row.Tag != tag {
			continue
		}
		exists = true
		for _, a := range row.Assets {
			if a.Name != file {
				continue
			}
			if a.UploadKey == key && a.Size == size {
				_ = os.Remove(path)
				reply(size, true)
			} else {
				problem(w, 409, "该版本已有同名附件，请先改名")
			}
			return
		}
		if len(row.Assets) >= 100 {
			problem(w, 409, "每个版本最多 100 个附件")
			return
		}
		break
	}
	if !exists {
		problem(w, 404, "未找到发布版本")
		return
	}
	var current int64
	st, e := os.Stat(path)
	if e == nil {
		current = st.Size()
	} else if !os.IsNotExist(e) {
		problem(w, 500, "无法读取上传进度")
		return
	}
	if op == "status" {
		reply(current, false)
		return
	}
	if op == "verify" {
		start, e := strconv.ParseInt(q.Get("offset"), 10, 64)
		if e != nil || start < 0 || start >= current || start%partBytes != 0 {
			problem(w, 400, "无效的校验位置")
			return
		}
		part, e := os.Open(path)
		if e != nil {
			problem(w, 409, "分片已失效")
			return
		}
		defer part.Close()
		n := min(partBytes, current-start)
		sum := sha256.New()
		_, e = io.CopyN(sum, io.NewSectionReader(part, start, n), n)
		if e != nil {
			problem(w, 500, "读取已有分片失败")
			return
		}
		if q.Get("mode") == "digest" {
			jsonReply(w, map[string]any{"offset": start + n, "sha256": hex.EncodeToString(sum.Sum(nil))})
			return
		}
		// Non-secure LAN origins may lack Web Crypto. Recheck bytes without
		// exposing partial data or trusting a filename, file size or timestamp.
		incoming := sha256.New()
		count, e := io.Copy(incoming, io.LimitReader(r.Body, n+1))
		if e != nil || count != n || !bytes.Equal(sum.Sum(nil), incoming.Sum(nil)) {
			problem(w, 409, "文件内容不同，请重新选择原文件，或取消后重新上传")
			return
		}
		reply(start+n, false)
		return
	}
	if op == "finish" {
		if current != size {
			problem(w, 409, "附件尚未上传完整，请继续上传")
			return
		}
		var a attachment
		if size == 0 {
			a, e = saveBlob(dir, "assets", strings.NewReader(""), "", 0)
		} else {
			a, e = sealPart(dir, path, size)
		}
		if e != nil {
			problem(w, 500, "校验或保存附件失败，请检查存储空间")
			return
		}
		a.UploadKey = key
		g.assetBody(w, r, uid, &a)
		// Retain the part on metadata contention so retrying finish is safe.
		if result, err := releases(dir); err == nil {
			for _, row := range result {
				if row.Tag == tag {
					for _, a := range row.Assets {
						if a.UploadKey == key {
							_ = os.Remove(path)
							return
						}
					}
				}
			}
		}
		return
	}
	offset, err := strconv.ParseInt(q.Get("offset"), 10, 64)
	if op != "append" || err != nil || offset < 0 || offset > size {
		problem(w, 400, "无效分片")
		return
	}
	if offset != current || current == size {
		jsonReply(w, map[string]any{"offset": current, "done": false, "recheck": true})
		return
	}
	expected := min(partBytes, size-current)
	if r.ContentLength >= 0 && r.ContentLength != expected {
		problem(w, 400, "分片长度不匹配")
		return
	}
	// Serialize admission only. A slow client must not block Git or other transfers.
	if os.IsNotExist(e) {
		if err := g.reserveUpload(folder, path); err != nil {
			problem(w, 409, "无法开始上传，请检查存储空间或清理未完成的上传（每仓库最多 8 份）")
			return
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		problem(w, 500, "无法写入临时文件")
		return
	}
	// Windows append-only handles cannot truncate an interrupted part.
	if _, err = f.Seek(current, io.SeekStart); err != nil {
		_ = f.Close()
		problem(w, 500, "无法定位上传分片")
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, expected+1))
	if err != nil || n != expected {
		rollback := f.Truncate(current)
		_ = f.Close()
		if rollback != nil {
			_ = os.Remove(path)
			problem(w, 500, "无法恢复分片，将重新开始上传")
			return
		}
		problem(w, 400, "分片传输中断，请重试")
		return
	}
	if err = f.Close(); err != nil {
		problem(w, 500, "写入分片失败")
		return
	}
	reply(current+n, false)
}

func (g *Gateway) reserveUpload(folder, path string) error {
	defer g.locks.take("uploads/"+folder, true, false)()
	if e := os.MkdirAll(folder, 0700); e != nil {
		return e
	}
	rows, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	if len(rows) >= 8 {
		return errors.New("too many pending uploads")
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	return f.Close()
}

// Complete parts are immutable. Link by digest to avoid a second 2 GiB copy.
// A volume without hard links falls back to the atomic streaming writer.
func sealPart(dir, path string, size int64) (a attachment, err error) {
	f, e := os.Open(path)
	if e != nil {
		return a, e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, f)
	if e != nil || n != size {
		return a, errors.New("incomplete upload")
	}
	a.Size = size
	a.SHA256 = hex.EncodeToString(h.Sum(nil))
	dst := blobName(dir, "assets", a.SHA256)
	if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return a, e
	}
	if e = os.Link(path, dst); e == nil {
		return a, nil
	}
	if st, err := os.Stat(dst); err == nil && st.Size() == n {
		return a, nil
	}
	return saveBlob(dir, "assets", io.NewSectionReader(f, 0, size), a.SHA256, size)
}

func (g *Gateway) expireUploads(dir string) {
	folder := filepath.Join(dir, partialFolder)
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		key, ok := strings.CutSuffix(entry.Name(), ".part")
		if !ok || !objectID.MatchString(key) || !entry.Type().IsRegular() {
			continue
		}
		if release := g.locks.take("part/"+key, false, true); release != nil {
			path := filepath.Join(folder, entry.Name())
			if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
				_ = os.Remove(path)
			}
			release()
		}
	}
}

type diskTotal struct{ Count, Bytes int64 }

func (g *Gateway) transferStorage(w http.ResponseWriter, r *http.Request, uid string) {
	name := r.URL.Query().Get("name")
	if r.Method != "GET" || scope(r, uid) != uid || !link.ValidName(name) {
		problem(w, 403, "只有仓库所有者可以查看用量")
		return
	}
	dir := filepath.Join(g.root, uid, name+".git")
	if m, e := readInfo(dir); e != nil || m.State == "trash" {
		problem(w, 404, "仓库不可用")
		return
	}
	result := map[string]diskTotal{}
	for _, kind := range []string{"assets", "lfs", "partials"} {
		var total diskTotal
		e := filepath.WalkDir(filepath.Join(dir, "fngit-"+kind), func(path string, d fs.DirEntry, e error) error {
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			if os.IsNotExist(e) {
				return nil
			}
			if e != nil {
				return e
			}
			if !d.Type().IsRegular() || !objectID.MatchString(strings.TrimSuffix(d.Name(), ".part")) {
				return nil
			}
			st, e := d.Info()
			if os.IsNotExist(e) {
				return nil
			}
			if e != nil {
				return e
			}
			total.Count++
			total.Bytes += st.Size()
			return nil
		})
		if e != nil {
			problem(w, 500, "统计失败，请稍后重试")
			return
		}
		result[kind] = total
	}
	jsonReply(w, result)
}
