package client

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// 只在模拟的浏览器中继中引入时延和硬断线，通道两端仍走真实 WebSocket 和 yamux。
func TestReleaseWeakNetwork(t *testing.T) {
	data := make([]byte, 4<<20)
	rand.Read(data)
	f, member := newResumeFixture(t, data)
	member("read")
	client, base := localAt(t, f.Addr, f.Storage)
	offset := 0
	for i, budget := range []int{256 << 10, 768 << 10} {
		sent, frames := 0, 0
		connectTestPeer(t, client, base, f.Origin, "1001", func(n int) bool {
			frames++
			time.Sleep(time.Duration(1+frames%4) * time.Millisecond)
			sent += n
			return sent <= budget
		})
		f.checkSaved(t, base, len(data), offset)
		res := f.request(t, base, "release-file", 200)
		if res.Header.Get("X-FnGit-Resumed") != strconv.Itoa(offset) {
			t.Fatalf("第 %d 次尝试未从 %d 字节处继续", i+1, offset)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		if !errors.Is(err, io.ErrUnexpectedEOF) || len(got) <= offset || len(got) >= len(data) || !bytes.Equal(got, data[:len(got)]) {
			t.Fatalf("第 %d 次断线，收到 %d 字节，旧缓存 %d，错误 %v", i+1, len(got), offset, err)
		}
		waitDownload(client)
		prefix, err := os.ReadFile(f.part())
		must(t, err)
		if !bytes.Equal(prefix, got) {
			t.Fatalf("断线后缓存长度 %d，收到 %d", len(prefix), len(got))
		}
		offset = len(prefix)
		t.Logf("第 %d 次断线，已缓存 %d 字节", i+1, offset)
		if client.status().Online {
			t.Fatal("断线后仍显示在线")
		}
		f.request(t, base, "release-file", 503)
	}
	connectTestPeer(t, client, base, f.Origin, "1001", nil)
	if client.status().Generation != 3 {
		t.Fatal("重连未更新桌面连接状态")
	}
	f.checkSaved(t, base, len(data), offset)
	f.verifyDownload(t, client, base, len(data), offset)
	client.Close()
	f.request(t, base, "release-file", 409)
}

// 断线时可能仍有附件列表请求正在解码，或新的下载任务刚刚开始。
func TestReleaseDisconnect(t *testing.T) {
	data := bytes.Repeat([]byte("abc"), 1<<16)
	f, _ := newResumeFixture(t, data)
	client, base := localAt(t, f.Addr, f.Storage)
	for range 5 {
		connectTestPeer(t, client, base, f.Origin, "1000", nil)
		start := make(chan struct{})
		var group sync.WaitGroup
		for i := range 12 {
			action := "release-files"
			if i%2 == 0 {
				action = "release-file"
			}
			req, err := http.NewRequestWithContext(t.Context(), "POST", base+"/api", f.payload(action))
			must(t, err)
			req.Header.Set("Origin", base)
			req.Header.Set("X-FnGit-UI", "1")
			group.Go(func() {
				<-start
				res, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Error(e)
					return
				}
				defer res.Body.Close()
				switch res.StatusCode {
				case 200, 409, 502, 503:
				default:
					t.Errorf("断线过程中 %s 返回 %d", action, res.StatusCode)
				}
				body, err := io.ReadAll(res.Body)
				if err != nil {
					if !errors.Is(err, io.ErrUnexpectedEOF) {
						t.Error(err)
					}
					return
				}
				if res.StatusCode == 200 {
					if action == "release-file" && !bytes.Equal(body, data) || action == "release-files" && !json.Valid(body) {
						t.Errorf("%s 在断线时返回了错误的完整响应", action)
					}
				}
			})
		}
		close(start)
		time.Sleep(time.Millisecond)
		client.Close()
		group.Wait()
	}
	connectTestPeer(t, client, base, f.Origin, "1000", nil)
	f.request(t, base, "release-files", 200)
}
