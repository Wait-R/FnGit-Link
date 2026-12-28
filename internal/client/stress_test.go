package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// 用管道控制读取速度，保证 Git 操作期间附件与 LFS 传输都没有结束。
type slowReceiver struct {
	*httptest.ResponseRecorder
	dst *io.PipeWriter
}

func (w slowReceiver) Write(p []byte) (int, error) { return w.dst.Write(p) }

func TestConcurrentTransfers(t *testing.T) {
	size, streams := 8<<20, 6
	if os.Getenv("FNGIT_LARGE") == "1" {
		size, streams = 110<<20, 12
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	data := make([]byte, size)
	rand.Read(data)
	f, _ := newResumeFixture(t, data)
	c, base := pairAt(t, f.Origin, "1000", f.Storage, f.Addr)
	_, provider := pairAt(t, f.Origin, "1000", t.TempDir(), "127.0.0.1:0")

	finish := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/stream/") {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", r.URL.Path)
			w.(http.Flusher).Flush()
			select {
			case <-finish:
				fmt.Fprint(w, "data: [DONE]\n\n")
			case <-r.Context().Done():
			case <-ctx.Done():
			}
			return
		}
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			t.Error(err)
			return
		}
		if _, err := io.Copy(w, r.Body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(model.Close)
	st := operate(t, provider, fmt.Sprintf(`{"action":"forward-add","target":%q}`, model.URL), 200)
	if len(st.Forwards) != 1 || !st.Forwards[0].Online {
		t.Fatal("模型服务未发布")
	}
	forward := base + "/f/" + st.Forwards[0].ID
	do := func(method, url string, body io.Reader) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, url, body)
		must(t, err)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != 200 {
			t.Fatalf("%s %s 返回 %s", method, url, res.Status)
		}
		return res
	}
	raw := data[:32<<10]
	test, err := io.ReadAll(do("POST", model.URL+"/echo", bytes.NewReader(raw)).Body)
	must(t, err)
	if !bytes.Equal(raw, test) {
		t.Fatalf("直连模拟服务仅返回 %d 字节", len(test))
	}
	var readers []io.ReadCloser
	for i := range streams {
		path := fmt.Sprintf("/stream/%d", i)
		body := do("GET", forward+path, nil).Body
		want := "data: " + path + "\n\n"
		line := make([]byte, len(want))
		_, err := io.ReadFull(body, line)
		must(t, err)
		if string(line) != want {
			t.Fatalf("流式响应串线，收到 %q", line)
		}
		readers = append(readers, body)
	}

	// 让附件接收端只读首块。助手仍通过同一 WebSocket 访问测试仓库。
	rd, wr := io.Pipe()
	defer rd.Close()
	req := httptest.NewRequestWithContext(ctx, "POST", "/api", f.payload("release-file"))
	req.Host, req.RemoteAddr = f.Addr, "127.0.0.1:12345"
	req.Header.Set("X-FnGit-UI", "1")
	req.Header.Set("Origin", base)
	receiver := slowReceiver{httptest.NewRecorder(), wr}
	go func() {
		c.ServeHTTP(receiver, req)
		wr.Close()
	}()
	stopRead := context.AfterFunc(ctx, func() { rd.CloseWithError(ctx.Err()) })
	defer stopRead()
	h := sha256.New()
	const first = 256 << 10
	_, err = io.CopyN(h, rd, first)
	must(t, err)
	f.request(t, base, "release-file", 409)
	repo := base + "/git/1000/Resume.git"
	// LFS 使用不同内容，避免串线时两条路径恰好校验出相同摘要。
	data[0] ^= 0xff
	oid := fmt.Sprintf("%x", sha256.Sum256(data))
	object := repo + "/info/lfs/objects/" + oid
	upload, send := io.Pipe()
	defer send.Close()
	put, err := http.NewRequestWithContext(ctx, "PUT", object, upload)
	must(t, err)
	put.ContentLength = int64(size)
	uploaded := make(chan error, 1)
	go func() {
		res, e := http.DefaultClient.Do(put)
		if e == nil {
			res.Body.Close()
			if res.StatusCode != 200 {
				e = fmt.Errorf("LFS 上传返回 %s", res.Status)
			}
		}
		uploaded <- e
	}()
	stopSend := context.AfterFunc(ctx, func() { send.CloseWithError(ctx.Err()) })
	defer stopSend()
	_, err = send.Write(data[:first])
	must(t, err)

	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "credential.helper=", "-c", "http.proxy=", "-c", "user.name=QA", "-c", "user.email=qa@example.invalid"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ALLOW_PROTOCOL=http", "GIT_TERMINAL_PROMPT=0", "NO_PROXY=127.0.0.1")
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("git %v 失败，%v %s", args, e, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("clone", "-q", repo, "work")
	dir = filepath.Join(dir, "work")
	must(t, os.WriteFile(filepath.Join(dir, "payload.bin"), data[:1<<20], 0600))
	git("add", "payload.bin")
	git("commit", "-m", "并发传输验证")
	git("push", "origin", "HEAD:refs/heads/transfer-test")
	head := git("rev-parse", "HEAD")
	if git("ls-remote", repo, "refs/heads/transfer-test") != head+"\trefs/heads/transfer-test" {
		t.Fatal("推送提交与远端不符")
	}

	// 恢复两条大文件传输，同时把每个短请求的唯一标识和二进制正文原样传回。
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	const rounds = 8
	for i := range streams {
		workers.Go(func() {
			for j := range rounds {
				payload := append([]byte(fmt.Sprintf("%d/%d:", i, j)), data[:32<<10]...)
				r, e := http.NewRequestWithContext(ctx, "POST", forward+"/echo", bytes.NewReader(payload))
				if e != nil {
					t.Error(e)
					return
				}
				res, e := http.DefaultClient.Do(r)
				if e != nil {
					t.Error(e)
					return
				}
				got, e := io.ReadAll(res.Body)
				res.Body.Close()
				if e != nil || res.StatusCode != 200 || !bytes.Equal(got, payload) {
					t.Errorf("转发 %d/%d 返回 %d，%v，收到 %d 字节", i, j, res.StatusCode, e, len(got))
					return
				}
			}
		})
	}
	workers.Go(func() {
		_, e := send.Write(data[first:])
		send.CloseWithError(e)
		if e != nil {
			t.Error(e)
		}
	})
	n, err := io.Copy(h, rd)
	must(t, err)
	if n+first != int64(size) || fmt.Sprintf("%x", h.Sum(nil)) != f.Digest {
		t.Fatal("附件长度或内容错误")
	}
	if _, err := os.Stat(f.part()); !os.IsNotExist(err) {
		t.Fatal("附件缓存未清理")
	}
	must(t, <-uploaded)
	got := sha256.New()
	n, err = io.Copy(got, do("GET", object, nil).Body)
	must(t, err)
	if n != int64(size) || fmt.Sprintf("%x", got.Sum(nil)) != oid {
		t.Fatal("LFS 对象长度或内容错误")
	}
	workers.Wait()
	close(finish)
	for i, body := range readers {
		tail, e := io.ReadAll(body)
		must(t, e)
		if string(tail) != "data: [DONE]\n\n" {
			t.Fatalf("流 %d 提前结束", i)
		}
	}
	git("fsck", "--full")
	if !t.Failed() {
		t.Logf("同一助手完成 Git 克隆和推送、%d MiB 附件、%d MiB LFS 往返、%d 路 SSE 和 %d 个短请求", size>>20, size>>20, streams, streams*rounds)
	}
}
