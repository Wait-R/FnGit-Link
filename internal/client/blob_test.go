package client

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fngitlink/internal/link"
)

func TestNarrowDownload(t *testing.T) {
	data := bytes.Repeat([]byte("fngit-data"), 22222)
	f, _ := newResumeFixture(t, data)
	c, a := pairAt(t, f.Origin, "1000", f.Storage, f.Addr)
	c.pace.Set(512)
	// 已缓存前缀不必对齐请求窗口。
	must(t, os.MkdirAll(filepath.Dir(f.part()), 0700))
	must(t, os.WriteFile(f.part(), data[:12345], 0600))
	f.verifyDownload(t, c, a, len(data), 12345)
	url := a + "/git/1000/Resume.git/info/lfs/objects/" + f.Digest
	req, e := http.NewRequest("PUT", url, bytes.NewReader(data))
	must(t, e)
	res, e := http.DefaultClient.Do(req)
	must(t, e)
	res.Body.Close()
	if res.StatusCode/100 != 2 {
		t.Fatal("测试 LFS 上传失败", res.Status)
	}
	for _, tc := range []struct {
		span       string
		start, end int
	}{
		{"", 0, len(data)}, {"bytes=12345-", 12345, len(data)}, {"bytes=123-180000", 123, 180001}, {"bytes=42-999999", 42, len(data)}, {"bytes=-22", len(data) - 22, len(data)},
	} {
		req, e := http.NewRequest("GET", url, nil)
		must(t, e)
		if tc.span != "" {
			req.Header.Set("Range", tc.span)
		}
		res, e := http.DefaultClient.Do(req)
		must(t, e)
		body, e := io.ReadAll(res.Body)
		res.Body.Close()
		must(t, e)
		code, cr := 200, ""
		if tc.span != "" {
			code, cr = 206, fmt.Sprintf("bytes %d-%d/%d", tc.start, tc.end-1, len(data))
		}
		if res.StatusCode != code || res.ContentLength != int64(tc.end-tc.start) || res.Header.Get("ETag") != `"`+f.Digest+`"` || res.Header.Get("Content-Range") != cr || !bytes.Equal(body, data[tc.start:tc.end]) {
			t.Fatalf("LFS 分段拼接异常 %s %s %d", tc.span, res.Status, len(body))
		}
	}
}

// 在已配对的大接收窗口上开启低速限制。两路合计 6 MiB 的耗时超过
// 多路复用流关闭超时，连续预读整对象会导致慢消费者提前遇到重置。
func TestLiveLimitDownloads(t *testing.T) {
	size := 96 << 10
	if os.Getenv("FNGIT_LARGE") == "1" {
		size = 3 << 20
	}
	data := bytes.Repeat([]byte("testdata"), 2*size/8)
	data[size]++
	f, _ := newResumeFixture(t, data)
	c, a := localAt(t, f.Addr, f.Storage)
	c.EnableDesktop()
	connectTestPeer(t, c, a, f.Origin, "1000", nil)
	url := a + "/git/1000/Resume.git/info/lfs/objects/" + f.Digest
	req, e := http.NewRequest("PUT", url, bytes.NewReader(data))
	must(t, e)
	res, e := http.DefaultClient.Do(req)
	must(t, e)
	res.Body.Close()
	if res.StatusCode/100 != 2 {
		t.Fatal("未写入临时对象")
	}
	operate(t, a, `{"action":"bandwidth","Rate":160}`, 200)
	start := time.Now()
	var jobs sync.WaitGroup
	for _, off := range []int{0, size} {
		jobs.Go(func() {
			req, e := http.NewRequestWithContext(t.Context(), "GET", url, nil)
			if e != nil {
				t.Error(e)
				return
			}
			end := off + size
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, end-1))
			r, e := http.DefaultClient.Do(req)
			if e != nil {
				t.Error(e)
				return
			}
			defer r.Body.Close()
			body, e := io.ReadAll(r.Body)
			if e != nil || r.StatusCode != 206 || !bytes.Equal(body, data[off:end]) {
				t.Errorf("运行中设限后分片异常 %d %d %v", off, len(body), e)
			}
		})
	}
	jobs.Wait()
	elapsed := time.Since(start)
	if elapsed < time.Duration(2*size)*time.Second/(160<<10)-80*time.Millisecond {
		t.Fatal("未执行本机总限速")
	}
	t.Logf("连接后设限，两段 %d KiB 同时下载 %v", size>>10, elapsed)
}

func TestBlobWindow(t *testing.T) {
	data := bytes.Repeat([]byte("01234567"), 12345)
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	for _, tc := range []string{"ok", "etag", "size", "offset", "status", "truncated", "cancel", "ifrange", "unlimited", "change"} {
		t.Run(tc, func(t *testing.T) {
			var count atomic.Int32
			started, stopped := make(chan struct{}), make(chan struct{})
			pace := &link.Pacer{}
			pace.Set(80)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := count.Add(1)
				if n == 1 && tc != "ifrange" && tc != "unlimited" && r.Header.Get("Range") != "bytes=0-16383" {
					t.Error("首次预读超出窗口")
				}
				w.Header().Set("ETag", `"`+digest+`"`)
				if n == 2 {
					switch tc {
					case "cancel":
						close(started)
						<-r.Context().Done()
						close(stopped)
						return
					case "etag":
						w.Header().Set("ETag", `"new"`)
					case "status":
						w.WriteHeader(412)
						return
					case "offset":
						r.Header.Set("Range", "bytes=0-16383")
					case "size":
						http.ServeContent(w, r, "blob", time.Time{}, bytes.NewReader(data[:len(data)-1]))
						return
					case "truncated":
						w.Header().Set("Content-Length", "16384")
						w.Header().Set("Content-Range", fmt.Sprintf("bytes 16384-32767/%d", len(data)))
						w.WriteHeader(206)
						w.Write(data[:12])
						return
					}
				}
				http.ServeContent(w, r, "blob", time.Time{}, bytes.NewReader(data))
			}))
			defer srv.Close()
			req, e := http.NewRequestWithContext(t.Context(), "GET", srv.URL, nil)
			must(t, e)
			if tc == "ifrange" {
				req.Header.Set("Range", "bytes=0-")
				req.Header.Set("If-Range", `"other"`)
			}
			if tc == "unlimited" {
				pace.Set(0)
			}
			tr := blobTransport{http.DefaultTransport, pace, digest}
			res, e := tr.RoundTrip(req)
			must(t, e)
			defer res.Body.Close()
			if tc == "cancel" {
				_, e = io.CopyN(io.Discard, res.Body, 16384)
				must(t, e)
				select {
				case <-started:
				case <-time.After(3 * time.Second):
					t.Fatal("未开始第二片")
				}
				res.Body.Close()
				select {
				case <-stopped:
				case <-time.After(3 * time.Second):
					t.Fatal("关闭后上游仍在等待")
				}
				return
			}
			if tc == "change" {
				pace.Set(0)
			}
			body, e := io.ReadAll(res.Body)
			switch tc {
			case "ok", "ifrange", "unlimited", "change":
				must(t, e)
				want := int32((len(data) + 16383) / 16384)
				if tc == "ifrange" || tc == "unlimited" {
					want = 1
				} else if tc == "change" {
					want = 2
				}
				if count.Load() != want || !bytes.Equal(data, body) {
					t.Fatal("请求次数或内容不符", count.Load(), len(body))
				}
			default:
				if !errors.Is(e, errBlobPart) && !errors.Is(e, io.ErrUnexpectedEOF) || count.Load() != 2 || len(body) >= len(data) || !bytes.Equal(body, data[:len(body)]) {
					t.Fatal("未中止异常拼接", e, len(body))
				}
			}
		})
	}
}
