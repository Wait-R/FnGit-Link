package client

import (
	"bufio"
	"bytes"
	"fmt"
	"fngitlink/internal/link"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocalRate(t *testing.T) {
	conf := t.TempDir()
	c, base := localAt(t, "127.0.0.1:0", conf)
	operate(t, base, `{"action":"bandwidth","Rate":160}`, 400)
	desktop, url := localAt(t, "127.0.0.1:0", conf)
	desktop.EnableDesktop()
	operate(t, url, `{"action":"bandwidth","Rate":1}`, 400)
	st := operate(t, url, `{"action":"bandwidth","Rate":160}`, 200)
	restored, _ := localAt(t, "127.0.0.1:0", conf)
	if st.Rate != 160 || restored.status().Rate != 160 || c.status().Rate != 0 {
		t.Fatal("本机设置隔离或恢复失败")
	}
}

// 给同一连接的全部下行帧串行分配每秒 250000 字节。实际传输走配对和复用协议。
func TestBandwidthMix(t *testing.T) {
	data := bytes.Repeat([]byte("bulk"), 160<<10)
	f, _ := newResumeFixture(t, data)
	_, a := pairAt(t, f.Origin, "1000", t.TempDir(), "127.0.0.1:0")
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{"data: one\n\n", "data: two\n\n", "data: [DONE]\n\n"} {
			fmt.Fprint(w, chunk)
			w.(http.Flusher).Flush()
			time.Sleep(25 * time.Millisecond)
		}
	}))
	defer model.Close()
	id := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":%q}`, model.URL), 200).Forwards[0].ID
	for _, rate := range []int{0, 160} {
		setSiteRate(t, f.Origin, rate)
		c, b := localAt(t, "127.0.0.1:0", t.TempDir())
		var next time.Time
		connectTestPeer(t, c, b, f.Origin, "1000", func(n int) bool {
			if time.Until(next) < 0 {
				next = time.Now()
			}
			next = next.Add(time.Duration(n) * time.Second / 250000)
			if d := time.Until(next); d > time.Millisecond {
				time.Sleep(d)
			}
			return true
		})
		start := time.Now()
		download, err := http.NewRequest("POST", b+"/api", f.payload("release-file"))
		must(t, err)
		download.Header.Set("X-FnGit-UI", "1")
		download.Header.Set("Origin", b)
		res, err := http.DefaultClient.Do(download)
		must(t, err)
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer res.Body.Close()
			body, e := io.ReadAll(res.Body)
			if e != nil || !bytes.Equal(body, data) {
				t.Error("大文件不完整")
			}
		}()
		var ms [2]int64
		var queries sync.WaitGroup
		for slot, path := range []string{"/git/1000/Resume.git/info/refs?service=git-upload-pack", "/f/" + id + "/v1/chat/completions"} {
			queries.Add(1)
			go func() {
				defer queries.Done()
				at := time.Now()
				r, e := http.Get(b + path)
				if e != nil {
					t.Error(e)
					return
				}
				defer r.Body.Close()
				reader := bufio.NewReader(r.Body)
				first, e := reader.ReadString('\n')
				ms[slot] = time.Since(at).Milliseconds()
				rest, e2 := io.ReadAll(reader)
				if e != nil || e2 != nil || r.StatusCode != 200 || slot == 1 && (first != "data: one\n" || !bytes.Contains(rest, []byte("[DONE]"))) {
					t.Error("交互响应异常")
				}
			}()
		}
		queries.Wait()
		wg.Wait()
		t.Logf("模拟 2 Mbps，大文件上限 %d KiB/s，Git 首行 %d ms，SSE 首行 %d ms，640 KiB 下载及交互共 %v", rate, ms[0], ms[1], time.Since(start))
		if rate != 0 && (ms[0] > 1500 || ms[1] > 1500 || time.Since(start) < 3800*time.Millisecond) {
			t.Error("优先级或带宽异常")
		}
	}
}

func setSiteRate(t *testing.T, origin string, rate int) {
	t.Helper()
	req, err := http.NewRequest("POST", origin+link.Base+"/v1/bandwidth", strings.NewReader(fmt.Sprintf(`{"Rate":%d}`, rate)))
	must(t, err)
	req.Header.Set("X-FnGit-Origin", origin)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "true")
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal("模拟管理员限速设置失败")
	}
}

// 两个账号、两条独立复用通道、两类文件。任何一条绕开全站队列都会使耗时明显缩短。
func TestSiteRateAcrossPeers(t *testing.T) {
	data := bytes.Repeat([]byte("bulk"), 48<<10)
	f, member := newResumeFixture(t, data)
	member("read")
	_, a := pairAt(t, f.Origin, "1000", f.Storage, f.Addr)
	_, b := pairAt(t, f.Origin, "1001", t.TempDir(), "127.0.0.1:0")
	path := "/git/1000/Resume.git/info/lfs/objects/" + f.Digest
	req, e := http.NewRequest("PUT", a+path, bytes.NewReader(data))
	must(t, e)
	put, e := http.DefaultClient.Do(req)
	must(t, e)
	put.Body.Close()
	if put.StatusCode/100 != 2 {
		t.Fatal("测试对象未写入")
	}
	setSiteRate(t, f.Origin, 160)
	start := time.Now()
	release := f.request(t, a, "release-file", 200)
	lfs, e := http.Get(b + path)
	must(t, e)
	defer lfs.Body.Close()
	results := make(chan time.Duration, 2)
	for _, r := range []*http.Response{release, lfs} {
		go func() {
			defer r.Body.Close()
			got, err := io.ReadAll(r.Body)
			if err != nil || r.StatusCode != 200 || !bytes.Equal(got, data) {
				t.Error("共享下载内容不符", r.Status, err)
			}
			results <- time.Since(start)
		}()
	}
	first, last := <-results, <-results
	t.Logf("两条连接各 192 KiB，完成时间 %v 和 %v，合计 %.1f KiB/s", first, last, 384/last.Seconds())
	if last < 2300*time.Millisecond || first < 1800*time.Millisecond {
		t.Fatal("总量或交替调度异常")
	}
	setSiteRate(t, f.Origin, 0)
}
