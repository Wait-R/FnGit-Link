package client

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"fngitlink/internal/link"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var releaseOwner = regexp.MustCompile("^[1-9][0-9]{0,9}$")
var releaseHash = regexp.MustCompile("^[0-9a-f]{64}$")

// A retry always authorizes a fresh request against the selected release.
// Only verified HTTP 206 responses may be joined with a private cached prefix.
func releasePart(storage, device, owner, name, tag, file, digest string) string {
	id := sha256.Sum256([]byte(strings.Join([]string{device, owner, name, tag, file, digest}, "\x00")))
	return filepath.Join(storage, "downloads", fmt.Sprintf("%x.part", id))
}
func usablePart(st os.FileInfo) bool {
	return st.Mode().IsRegular() && st.Size() > 0 && st.Size() < 2<<30 && time.Since(st.ModTime()) <= 24*time.Hour
}

func (c *Client) beginPart(path string) (*os.File, int64, bool) {
	c.partsMu.Lock()
	defer c.partsMu.Unlock()
	if c.activeParts[path] {
		return nil, 0, false
	}
	if c.activeParts == nil {
		c.activeParts = map[string]bool{}
	}
	f, n := c.openPart(path)
	c.activeParts[path] = true
	return f, n, true
}
func (c *Client) endPart(path string) {
	c.partsMu.Lock()
	delete(c.activeParts, path)
	c.partsMu.Unlock()
}
func (c *Client) openPart(path string) (*os.File, int64) {
	folder := filepath.Dir(path)
	if os.MkdirAll(folder, 0700) != nil {
		return nil, 0
	}
	list, _ := os.ReadDir(folder)
	pending := 0
	for _, f := range list {
		if !strings.HasSuffix(f.Name(), ".part") || !releaseHash.MatchString(strings.TrimSuffix(f.Name(), ".part")) {
			continue
		}
		st, e := f.Info()
		if e != nil || !st.Mode().IsRegular() {
			continue
		}
		if !usablePart(st) && !c.activeParts[filepath.Join(folder, f.Name())] {
			_ = os.Remove(filepath.Join(folder, f.Name()))
		} else {
			pending++
		}
	}
	st, e := os.Lstat(path)
	if e == nil && !usablePart(st) || e != nil && (!os.IsNotExist(e) || pending >= 4) {
		return nil, 0
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, 0
	}
	st, e = f.Stat()
	if e != nil {
		f.Close()
		return nil, 0
	}
	return f, st.Size()
}

// The device and repository are fixed at selection. User data is restricted
// to URL query values. A download cannot select an arbitrary HTTP endpoint.
func (c *Client) releaseTransfer(w http.ResponseWriter, r *http.Request, action, origin, owner, name, tag, file, digest string) {
	c.mu.RLock()
	peer, device, storage := c.peer, c.origin, c.fwd.storage
	c.mu.RUnlock()
	fail := func(n int, msg string) { http.Error(w, msg, n) }
	if sink, ok := w.(*taskSink); ok && sink.peer != peer {
		fail(409, "连接已变化")
		return
	}
	if device == "" || origin != device {
		fail(409, "飞牛连接已变化，请重新选择仓库")
		return
	}
	if peer == nil || peer.IsClosed() {
		fail(503, "飞牛连接暂时中断，请稍后重试")
		return
	}
	if !releaseOwner.MatchString(owner) || !link.ValidName(name) {
		fail(400, "仓库信息无效")
		return
	}
	q := url.Values{"owner": {owner}, "name": {name}}
	download := action == "release-file"
	if download {
		if tag == "" || file == "" || !releaseHash.MatchString(digest) {
			fail(400, "附件信息无效")
			return
		}
		q.Set("tag", tag)
		q.Set("file", file)
		q.Set("digest", digest)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Hour)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "GET", "http://link/"+action+"?"+q.Encode(), nil)
	if e != nil {
		fail(400, "附件请求无效")
		return
	}
	var part *os.File
	var offset int64
	var clear bool
	if download && storage != "" {
		c.downloadMu.RLock()
		defer c.downloadMu.RUnlock()
		path := releasePart(storage, device, owner, name, tag, file, digest)
		var ok bool
		part, offset, ok = c.beginPart(path)
		if !ok {
			fail(409, "请等待当前附件传输完成")
			return
		}
		defer c.endPart(path)
		if part != nil {
			defer func() {
				part.Close()
				if clear || offset == 0 {
					_ = os.Remove(path)
				}
			}()
			if offset > 0 {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			}
		}
	}
	var transport http.RoundTripper = peer.Transport
	if download {
		transport = blobTransport{peer.Transport, &c.pace, digest}
	}
	res, e := transport.RoundTrip(req)
	if e == nil && offset > 0 && res.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		// 进程可能在写完缓存后、删除它之前退出。只重试一次，保留原摘要和授权通道。
		res.Body.Close()
		offset = 0
		full := req.Clone(ctx)
		full.Header.Del("Range")
		res, e = transport.RoundTrip(full)
	}
	if e != nil {
		fail(502, "读取中断，请重新连接飞牛")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && !(download && offset > 0 && res.StatusCode == 206) {
		if res.StatusCode == 416 {
			clear = true
			fail(409, "旧分片已失效，请重试")
			return
		}
		if res.StatusCode == 412 {
			clear = true
			fail(412, "附件已变化，请重新选择")
			return
		}
		fail(404, "请确认有读取权限、附件仍在且飞牛端已升级到 0.4.1-1")
		return
	}
	if !download {
		w.Header().Set("Content-Type", "application/json")
		var list struct {
			Session  string
			Releases []struct {
				Tag   string
				Files []struct {
					Name, SHA256 string
					Size, Saved  int64
				}
			}
		}
		if json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&list) != nil {
			fail(502, "附件列表无效")
			return
		}
		list.Session = ""
		c.actions.Lock()
		if c.queue != nil && c.queue.peer == peer {
			list.Session = c.queue.session
		}
		c.actions.Unlock()
		if storage != "" {
			for _, release := range list.Releases {
				for i := range release.Files {
					f := &release.Files[i]
					f.Saved = 0
					path := releasePart(storage, device, owner, name, release.Tag, f.Name, f.SHA256)
					if st, e := os.Lstat(path); e == nil && usablePart(st) && st.Size() < f.Size {
						f.Saved = st.Size()
					}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(list)
		return
	}
	if res.ContentLength < 0 || res.ContentLength > 2<<30 || res.Header.Get("ETag") != "\""+digest+"\"" {
		fail(502, "附件信息与选择不一致")
		return
	}
	if res.StatusCode == 206 {
		total := offset + res.ContentLength
		if res.ContentLength == 0 || total > 2<<30 || res.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, total-1, total) {
			clear = true
			fail(502, "附件续传范围不一致")
			return
		}
	} else if part != nil {
		if part.Truncate(0) != nil {
			fail(500, "无法准备下载缓存")
			return
		}
		offset = 0
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength+offset, 10))
	w.Header().Set("ETag", "\""+digest+"\"")
	// 只对网络响应限速，不重复限制断点前的本地缓存。
	body := c.pace.Reader(ctx, res.Body)
	if part == nil {
		_, _ = io.Copy(w, body)
		return
	}
	w.Header().Set("X-FnGit-Resumed", strconv.FormatInt(offset, 10))
	if offset > 0 {
		// 拼接时边传边校验，摘要匹配才发出最后一个字节。损坏的缓存不能形成
		// 完整响应，桌面端会丢弃临时文件，下一次请求从头开始。
		sum := sha256.New()
		if _, err := io.CopyN(io.MultiWriter(w, sum), part, offset); err != nil {
			return
		}
		if _, err := io.CopyN(io.MultiWriter(w, part, sum), body, res.ContentLength-1); err != nil {
			return
		}
		var last [1]byte
		if _, err := io.ReadFull(body, last[:]); err != nil {
			return
		}
		sum.Write(last[:])
		if fmt.Sprintf("%x", sum.Sum(nil)) != digest {
			clear = true
			return
		}
		_, err := w.Write(last[:])
		clear = err == nil
		return
	}
	n, err := io.Copy(io.MultiWriter(w, part), body)
	offset += n
	if err == nil && n == res.ContentLength {
		clear = true
	}
}
