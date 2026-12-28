package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fngitlink/internal/gateway"
	"fngitlink/internal/link"
	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
)

type resumeFixture struct {
	Origin, Addr, Storage, Digest string
}

func (f resumeFixture) payload(action string) io.Reader {
	return strings.NewReader(fmt.Sprintf(`{"action":%q,"origin":%q,"owner":"1000","name":"Resume","tag":"v1","file":"sample.bin","digest":%q}`, action, f.Origin, f.Digest))
}

// 在桌面接收端中断写入，不依赖套接字缓冲区大小或计时。缓存只由助手写入。
type interruptedDownload struct{ *httptest.ResponseRecorder }

func (w interruptedDownload) Write(p []byte) (int, error) {
	if w.Body.Len() >= 1<<20 {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}

func interruptReleaseDownload(t *testing.T) {
	t.Helper()
	var f resumeFixture
	must(t, json.NewDecoder(os.Stdin).Decode(&f))
	c, base := pairAt(t, f.Origin, "1001", f.Storage, f.Addr)
	req := httptest.NewRequest("POST", "/api", f.payload("release-file"))
	req.Host, req.RemoteAddr = f.Addr, "127.0.0.1:12345"
	req.Header.Set("Origin", base)
	req.Header.Set("X-FnGit-UI", "1")
	w := interruptedDownload{httptest.NewRecorder()}
	c.ServeHTTP(w, req)
	if w.Code != 200 || w.Header().Get("X-FnGit-Resumed") != "0" || w.Body.Len() < 1<<20 {
		t.Fatalf("首次下载异常，状态码 %d，收到 %d 字节", w.Code, w.Body.Len())
	}
}

func newResumeFixture(t *testing.T, data []byte) (resumeFixture, func(string)) {
	t.Helper()
	root := t.TempDir()
	srv := httptest.NewServer(gateway.New(root))
	t.Cleanup(srv.Close)
	post := func(path string, body io.Reader) {
		t.Helper()
		req, err := http.NewRequest("POST", srv.URL+link.Base+"/v1/"+path, body)
		must(t, err)
		req.Header.Set("Origin", srv.URL)
		req.Header.Set("X-FnGit-Origin", srv.URL)
		req.Header.Set("X-Trim-Userid", "1000")
		if strings.HasPrefix(path, "asset?") {
			req.Header.Set("Content-Type", "application/octet-stream")
		} else {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		if res.StatusCode != 200 {
			msg, _ := io.ReadAll(io.LimitReader(res.Body, 256))
			t.Fatalf("%s 返回 %d，%s", path, res.StatusCode, msg)
		}
	}
	member := func(role string) {
		t.Helper()
		post("repository", strings.NewReader(fmt.Sprintf(`{"Name":"Resume","Action":"member","User":"1001","Role":%q}`, role)))
	}
	post("repositories", strings.NewReader(`{"Name":"Resume","Action":"create","Readme":true}`))
	repo, err := git.PlainOpen(filepath.Join(root, "1000", "Resume.git"))
	must(t, err)
	head, err := repo.Head()
	must(t, err)
	must(t, repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewTagReferenceName("v1"), head.Hash())))
	must(t, repo.Close())
	post("repository", strings.NewReader(`{"Name":"Resume","Action":"release","Tag":"v1"}`))
	post("asset?name=Resume&tag=v1&file=sample.bin", bytes.NewReader(data))
	return resumeFixture{
		Origin: srv.URL, Addr: fmt.Sprintf("127.0.0.1:%d", freePort(t)),
		Storage: t.TempDir(), Digest: fmt.Sprintf("%x", sha256.Sum256(data)),
	}, member
}

func TestReleaseResumeAcrossProcesses(t *testing.T) {
	if os.Getenv("FNGIT_TEST_INTERRUPT_DOWNLOAD") == "1" {
		interruptReleaseDownload(t)
		return
	}
	size := 4 << 20
	if os.Getenv("FNGIT_LARGE") == "1" {
		size = 110 << 20
	}
	data := make([]byte, size)
	rand.Read(data)
	f, member := newResumeFixture(t, data)
	member("read")

	// 父进程保留模拟 NAS，子进程退出后再启动第二个助手实例。
	input, err := json.Marshal(f)
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestReleaseResumeAcrossProcesses$")
	cmd.Env = append(os.Environ(), "FNGIT_TEST_INTERRUPT_DOWNLOAD=1")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("首次下载进程失败，%v\n%s", err, out)
	}
	path := releasePart(f.Storage, f.Origin, "1000", "Resume", "v1", "sample.bin", f.Digest)
	prefix, err := os.ReadFile(path)
	must(t, err)
	offset := len(prefix)
	if offset < 1<<20 || offset >= size || !bytes.Equal(prefix, data[:offset]) {
		t.Fatalf("中断后的缓存与原文件前缀不符，缓存大小 %d", offset)
	}

	member("remove")
	client, base := pairAt(t, f.Origin, "1001", f.Storage, f.Addr)
	request := func(action string, want int) *http.Response {
		t.Helper()
		req, err := http.NewRequest("POST", base+"/api", f.payload(action))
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
	for _, action := range []string{"release-files", "release-file"} {
		denied := request(action, 404)
		body, err := io.ReadAll(io.LimitReader(denied.Body, 1024))
		must(t, err)
		if !strings.HasPrefix(denied.Header.Get("Content-Type"), "text/plain") ||
			denied.Header.Get("X-FnGit-Resumed") != "" || denied.Header.Get("ETag") != "" ||
			len(body) == 1024 || bytes.Contains(body, []byte(f.Digest)) || bytes.Contains(body, prefix[:32]) {
			t.Fatalf("撤权后 %s 仍返回附件数据或信息", action)
		}
	}
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(prefix, after) {
		t.Fatal("撤权后的请求改变了缓存")
	}
	member("read")
	checkSaved := func(want int) {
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
		must(t, json.NewDecoder(request("release-files", 200).Body).Decode(&list))
		if len(list.Releases) != 1 || list.Releases[0].Tag != "v1" || len(list.Releases[0].Files) != 1 {
			t.Fatal("未找到唯一测试附件")
		}
		file := list.Releases[0].Files[0]
		if file.Name != "sample.bin" || file.SHA256 != f.Digest || file.Size != size || file.Saved != want {
			t.Fatalf("下载任务与磁盘不符，%+v，预期缓存 %d 字节", file, want)
		}
	}
	checkSaved(offset)
	res := request("release-file", 200)
	if got := res.Header.Get("X-FnGit-Resumed"); got != strconv.Itoa(offset) {
		t.Fatalf("续传偏移量 %q，预期 %d", got, offset)
	}
	h := sha256.New()
	n, err := io.Copy(h, res.Body)
	must(t, err)
	if n != int64(size) || res.ContentLength != n || fmt.Sprintf("%x", h.Sum(nil)) != f.Digest {
		t.Fatalf("续传后长度或 SHA-256 不符，收到 %d 字节", n)
	}
	// 最后一个响应字节可能先于服务端的延迟清理到达，等下载处理函数释放锁。
	client.downloadMu.Lock()
	client.downloadMu.Unlock()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("下载完成后未确认缓存清除，%v", err)
	}
	checkSaved(0)
	t.Logf("中断缓存 %d 字节，撤权拒绝，恢复只读后续传 %d 字节，完整文件 %d 字节，SHA-256 和缓存清理通过", offset, size-offset, n)
}
