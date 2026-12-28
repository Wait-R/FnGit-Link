package client

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fngitlink/internal/link"
)

func (f resumeFixture) part() string {
	return releasePart(f.Storage, f.Origin, "1000", "Resume", "v1", "sample.bin", f.Digest)
}

func (f resumeFixture) request(t *testing.T, base, action string, want int) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "POST", base+"/api", f.payload(action))
	must(t, err)
	req.Header.Set("Origin", base)
	req.Header.Set("X-FnGit-UI", "1")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != want {
		t.Fatalf("%s 返回 %d，预期 %d", action, res.StatusCode, want)
	}
	return res
}

func (f resumeFixture) checkSaved(t *testing.T, base string, size, want int) {
	t.Helper()
	var list struct {
		Releases []struct {
			Tag   string
			Files []struct {
				Name, SHA256 string
				Size, Saved  int
			}
		}
	}
	res := f.request(t, base, "release-files", 200)
	defer res.Body.Close()
	must(t, json.NewDecoder(res.Body).Decode(&list))
	if len(list.Releases) != 1 || list.Releases[0].Tag != "v1" || len(list.Releases[0].Files) != 1 {
		t.Fatal("未找到唯一测试附件")
	}
	file := list.Releases[0].Files[0]
	if file.Name != "sample.bin" || file.SHA256 != f.Digest || file.Size != size || file.Saved != want {
		t.Fatalf("下载任务与磁盘不符，%+v，预期缓存 %d 字节", file, want)
	}
}

func waitDownload(c *Client) {
	// 接收端可能在助手清理文件之前读完最后一个字节。
	c.downloadMu.Lock()
	c.downloadMu.Unlock()
}

func (f resumeFixture) verifyDownload(t *testing.T, c *Client, base string, size, offset int) {
	t.Helper()
	res := f.request(t, base, "release-file", 200)
	defer res.Body.Close()
	if got := res.Header.Get("X-FnGit-Resumed"); got != strconv.Itoa(offset) {
		t.Fatalf("续传偏移量 %q，预期 %d", got, offset)
	}
	h := sha256.New()
	n, err := io.Copy(h, res.Body)
	must(t, err)
	if n != int64(size) || res.ContentLength != n || fmt.Sprintf("%x", h.Sum(nil)) != f.Digest {
		t.Fatalf("续传后长度或 SHA-256 不符，收到 %d 字节", n)
	}
	waitDownload(c)
	if _, err := os.Stat(f.part()); !os.IsNotExist(err) {
		t.Fatalf("下载完成后未确认缓存清除，%v", err)
	}
	f.checkSaved(t, base, size, 0)
}

func TestReleaseCache(t *testing.T) {
	data := bytes.Repeat([]byte("cache-test"), 1<<15)
	setup := func(t *testing.T) (resumeFixture, *Client, string) {
		t.Helper()
		f, member := newResumeFixture(t, data)
		member("read")
		c, base := pairAt(t, f.Origin, "1001", f.Storage, f.Addr)
		must(t, os.MkdirAll(filepath.Dir(f.part()), 0700))
		return f, c, base
	}
	old := time.Now().Add(-25 * time.Hour)
	t.Run("expired", func(t *testing.T) {
		f, client, base := setup(t)
		folder := filepath.Dir(f.part())
		for _, p := range []string{f.part(), filepath.Join(folder, "unrelated.part")} {
			must(t, os.WriteFile(p, data[:120], 0600))
			must(t, os.Chtimes(p, old, old))
		}
		f.checkSaved(t, base, len(data), 0)
		f.verifyDownload(t, client, base, len(data), 0)
		got, err := os.ReadFile(filepath.Join(folder, "unrelated.part"))
		must(t, err)
		if !bytes.Equal(got, data[:120]) {
			t.Fatal("清理影响了无关文件")
		}
	})
	t.Run("capacity", func(t *testing.T) {
		f, client, base := setup(t)
		var paths []string
		for i := 0; i < 4; i++ {
			p := releasePart(f.Storage, f.Origin, "1000", "Resume", "v1", fmt.Sprintf("%d.bin", i), f.Digest)
			paths = append(paths, p)
			must(t, os.WriteFile(p, data[:i+1], 0600))
		}
		// 第五项可以直传，不能挤掉前四个任务。
		res := f.request(t, base, "release-file", 200)
		got, err := io.ReadAll(res.Body)
		must(t, err)
		waitDownload(client)
		if !bytes.Equal(got, data) || res.Header.Get("X-FnGit-Resumed") != "" {
			t.Fatal("满额时直传异常")
		}
		for i, p := range paths {
			got, e := os.ReadFile(p)
			must(t, e)
			if !bytes.Equal(got, data[:i+1]) {
				t.Fatal("已有缓存被覆盖")
			}
		}
		// 崩溃留下的空文件和过期文件不应阻塞新任务。
		must(t, os.Truncate(paths[0], 0))
		f.verifyDownload(t, client, base, len(data), 0)
		if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
			t.Fatal("空缓存仍存在")
		}
		// 其余三项仍在，第四项剩一个字节时仍应使用原缓存。
		must(t, os.WriteFile(f.part(), data[:len(data)-1], 0600))
		f.verifyDownload(t, client, base, len(data), len(data)-1)
	})
	t.Run("out-of-range", func(t *testing.T) {
		f, client, base := setup(t)
		must(t, os.WriteFile(f.part(), data, 0600))
		f.checkSaved(t, base, len(data), 0)
		f.verifyDownload(t, client, base, len(data), 0)
	})
	t.Run("corrupt", func(t *testing.T) {
		f, client, base := setup(t)
		must(t, os.WriteFile(f.part(), []byte("broken"), 0600))
		res := f.request(t, base, "release-file", 200)
		n, err := io.Copy(io.Discard, res.Body)
		if !errors.Is(err, io.ErrUnexpectedEOF) || n >= int64(len(data)) {
			t.Fatalf("损坏前缀仍被当作完整响应，%d 字节，%v", n, err)
		}
		waitDownload(client)
		f.checkSaved(t, base, len(data), 0)
		f.verifyDownload(t, client, base, len(data), 0)
	})
	t.Run("replacement", func(t *testing.T) {
		f, client, base := setup(t)
		must(t, os.WriteFile(f.part(), data[:100], 0600))
		replace := func(extra string, b io.Reader) {
			t.Helper()
			r, e := http.NewRequest("POST", f.Origin+link.Base+"/v1/asset?name=Resume&tag=v1&file=sample.bin"+extra, b)
			must(t, e)
			r.Header.Set("X-Trim-Userid", "1000")
			r.Header.Set("Origin", f.Origin)
			r.Header.Set("X-FnGit-Origin", f.Origin)
			res, e := http.DefaultClient.Do(r)
			must(t, e)
			defer res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatal(res.Status)
			}
		}
		replace("&remove=1&digest="+f.Digest, nil)
		replace("", strings.NewReader("new content"))
		f.request(t, base, "release-file", 412)
		waitDownload(client)
		if _, err := os.Stat(f.part()); !os.IsNotExist(err) {
			t.Error("已替换附件的旧缓存仍占用名额")
		}
		updated := f
		updated.Digest = fmt.Sprintf("%x", sha256.Sum256([]byte("new content")))
		updated.checkSaved(t, base, len("new content"), 0)
		updated.verifyDownload(t, client, base, len("new content"), 0)
	})
}
