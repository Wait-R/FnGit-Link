package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
)

// Inspect new history, including deleted files. Stream the revision walk so
// large repositories don't need an unbounded list of blobs in memory.
func (g *Gateway) syncLargeFiles(ctx context.Context, r *gitHubRemote, dir, work, tip, old, right string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := []string{"rev-list", "--objects", "--no-object-names", "--filter=blob:limit=1025", tip}
	if old != "" && old != tip {
		args = append(args, "^"+old)
	}
	scan := g.gitCommand(ctx, work, nil, args...)
	pipe, e := scan.StdoutPipe()
	bad := errors.New("检查 LFS 指针失败，请检查系统 Git 版本和仓库")
	if e != nil || scan.Start() != nil {
		return bad
	}
	defer func() {
		cancel()
		if scan.ProcessState == nil {
			_ = scan.Wait()
		}
	}()
	seen := map[string]bool{}
	chunk := func(ids []string) error {
		if len(ids) == 0 {
			return nil
		}
		checks, e := g.gitRun(ctx, work, nil, strings.Join(ids, "\n")+"\n", "cat-file", "--batch-check")
		if e != nil {
			return bad
		}
		var small []string
		for _, l := range strings.Split(checks, "\n") {
			f := strings.Fields(l)
			if len(f) != 3 {
				return bad
			}
			size, e := strconv.Atoi(f[2])
			if e != nil {
				return bad
			}
			if f[1] == "blob" && size >= 100 && size <= 1024 {
				small = append(small, f[0])
			}
		}
		if len(small) == 0 {
			return nil
		}
		raw, e := g.gitRun(ctx, work, nil, strings.Join(small, "\n")+"\n", "cat-file", "--batch")
		if e != nil {
			return bad
		}
		for i := range small {
			header, data, _ := strings.Cut(raw, "\n")
			f := strings.Fields(header)
			if len(f) != 3 || f[0] != small[i] {
				return bad
			}
			size, _ := strconv.Atoi(f[2])
			if len(data) < size && i < len(small)-1 {
				return bad
			}
			body := data[:min(len(data), size)]
			raw = data[min(size+1, len(data)):]
			if !strings.HasPrefix(body, "version https://git-lfs.github.com/spec/v1\n") {
				continue
			}
			var oid string
			var n int64 = -1
			for _, l := range strings.Split(body, "\n") {
				if strings.HasPrefix(l, "oid sha256:") {
					oid = strings.TrimPrefix(l, "oid sha256:")
				}
				if s, ok := strings.CutPrefix(l, "size "); ok {
					n, e = strconv.ParseInt(s, 10, 64)
					if e != nil {
						return bad
					}
				}
			}
			if !objectID.MatchString(oid) || n < 0 || n > blobLimit {
				return errors.New("LFS 指针无效或对象超过 2 GiB")
			}
			if seen[oid] {
				continue
			}
			seen[oid] = true
			if e = g.transferLFS(ctx, r, dir, lfsObject{oid, n}, tip != right); e != nil {
				return e
			}
		}
		return nil
	}
	in := bufio.NewScanner(pipe)
	var ids []string
	for in.Scan() {
		if !revisionID.MatchString(in.Text()) {
			return bad
		}
		ids = append(ids, in.Text())
		if len(ids) >= 1024 {
			if e := chunk(ids); e != nil {
				return e
			}
			ids = ids[:0]
		}
	}
	if in.Err() != nil || scan.Wait() != nil {
		return bad
	}
	return chunk(ids)
}

type lfsAction struct {
	Href   string
	Header map[string]string
}

// 每次传输独占计数。HTTP 请求取消后即使仍有读操作，也不会覆盖下一次传输。
type lfsProgress struct {
	size int64
	read atomic.Int64
}

func (p *lfsProgress) Write(b []byte) (int, error) {
	p.read.Add(int64(len(b)))
	return len(b), nil
}

func (g *Gateway) transferLFS(ctx context.Context, r *gitHubRemote, dir string, obj lfsObject, needPush bool) error {
	path := blobName(dir, "lfs", obj.OID)
	st, e := os.Stat(path)
	present := e == nil && st.Size() == obj.Size
	if present && !needPush {
		return nil
	}
	g.syncStep(dir, "核对 GitHub LFS 对象")
	defer g.syncStep(dir, "核对并传输 Git LFS 对象")
	progress := &lfsProgress{size: obj.Size}
	op := "download"
	if present {
		op = "upload"
	}
	b, _ := json.Marshal(map[string]any{"operation": op, "transfers": []string{"basic"}, "objects": []lfsObject{obj}})
	res, e := r.send(ctx, "POST", r.gitURL+"/info/lfs/objects/batch", lfsMime, lfsMime, bytes.NewReader(b), -1, true)
	if e != nil {
		return e
	}
	var batch struct {
		Objects []struct {
			lfsObject
			Actions map[string]lfsAction
			Error   *struct{ Code int }
		}
	}
	if e := decodeHub(res.Body, &batch); e != nil {
		return e
	}
	if len(batch.Objects) != 1 || batch.Objects[0].lfsObject != obj {
		return errors.New("GitHub LFS 返回的对象与请求不符")
	}
	// 批量接口本身可能成功，具体对象仍可能超时、限流或暂时不可用。
	if failure := batch.Objects[0].Error; failure != nil {
		if code := failure.Code; code == 408 || code == 429 || code >= 500 && code <= 599 {
			return hubHTTPError(&http.Response{StatusCode: code, Header: res.Header}, false)
		}
		return errors.New("GitHub 缺少 LFS 对象或配额不足")
	}
	actions := batch.Objects[0].Actions
	if op == "download" {
		g.syncProgress(dir, "下载 GitHub LFS 对象", progress)
		response, err := r.lfsAction(ctx, actions[op], "GET", nil, 0, obj.OID)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if item, err := saveBlob(dir, "lfs", io.TeeReader(response.Body, progress), obj.OID, obj.Size); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if item.Size < obj.Size && item.SHA256 != "" {
				return temporary("GitHub LFS 下载中断")
			}
			return errors.New("GitHub LFS 下载或 SHA-256 校验失败")
		}
	} else if a, ok := actions[op]; ok {
		// 先核对可选的校验操作，避免每轮都传完整个对象后才发现地址不受支持。
		verify, check := actions["verify"]
		if check && !r.validLFSAction(verify.Href, "POST", obj.OID) {
			return errors.New("拒绝未知的 LFS 校验端点")
		}
		f, e := os.Open(path)
		if e != nil {
			return errors.New("找不到本地 LFS 对象")
		}
		defer f.Close()
		g.syncProgress(dir, "上传 GitHub LFS 对象", progress)
		response, e := r.lfsAction(ctx, a, "PUT", io.TeeReader(f, progress), obj.Size, obj.OID)
		if e != nil {
			return e
		}
		response.Body.Close()
		if check {
			g.syncStep(dir, "校验 GitHub LFS 上传结果")
			b, _ := json.Marshal(obj)
			res, e := r.lfsAction(ctx, verify, "POST", bytes.NewReader(b), int64(len(b)), obj.OID)
			if e != nil {
				return e
			}
			res.Body.Close()
		}
	}
	return nil
}

// GitHub 将上传后的校验放在独立域名。只接受对应仓库和对象的 POST，
// 不把它用作文件存储地址，也不向它传递批量接口的仓库令牌。
func (r *gitHubRemote) validLFSAction(href, method, oid string) bool {
	u, err := url.Parse(href)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if strings.EqualFold(u.Hostname(), "lfs.github.com") {
		if method != "POST" || u.Scheme != "https" || !strings.EqualFold(u.Host, "lfs.github.com") ||
			!validGitHubSlug(r.slug) || !objectID.MatchString(oid) || u.RawPath != "" {
			return false
		}
		slug, ok := strings.CutSuffix(u.Path, "/objects/"+oid+"/verify")
		return ok && strings.EqualFold(slug, "/"+r.slug)
	}
	return safeStorage(u) || strings.HasPrefix(href, r.gitURL+"/info/lfs/")
}

func (r *gitHubRemote) lfsAction(ctx context.Context, a lfsAction, method string, in io.Reader, size int64, oid string) (*http.Response, error) {
	if !r.validLFSAction(a.Href, method, oid) {
		return nil, errors.New("拒绝未知的 LFS 存储端点")
	}
	req, e := http.NewRequestWithContext(ctx, method, a.Href, in)
	if e != nil {
		return nil, errors.New("LFS 操作地址无效")
	}
	for k, v := range a.Header {
		req.Header.Set(k, v)
	}
	if method == "POST" {
		req.Header.Set("Content-Type", lfsMime)
		req.Header.Set("Accept", lfsMime)
	} else if method == "PUT" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	req.ContentLength = size
	res, e := r.client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, temporary("GitHub LFS 连接失败")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, hubHTTPError(res, false)
	}
	return res, nil
}
