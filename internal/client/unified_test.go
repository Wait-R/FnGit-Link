package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"fngitlink/internal/gateway"
	"fngitlink/internal/link"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func portalNAS(t *testing.T, root string) *httptest.Server {
	g := gateway.NewUnified(root, "#1000")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Trim-Userid") == "1000" {
			r.Header.Set("X-Trim-Isadmin", "true")
		}
		g.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}
func portalClient(t *testing.T, s *httptest.Server, uid, home string) (*Client, string) {
	c, base := localAt(t, "127.0.0.1:0", home)
	c.unified = true
	c.EnableDesktop()
	connectTestPeer(t, c, base, s.URL, uid, nil)
	return c, base
}
func changePort(t *testing.T, s *httptest.Server, uid, body string, want int) string {
	t.Helper()
	method := "POST"
	if body == "" {
		method = "GET"
	}
	req, err := http.NewRequest(method, s.URL+link.GatewayBase+"/v1/ports", strings.NewReader(body))
	must(t, err)
	req.Header.Set("X-Trim-Userid", uid)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", s.URL)
	req.Header.Set("X-FnGit-Origin", s.URL)
	res, err := s.Client().Do(req)
	must(t, err)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	must(t, err)
	if res.StatusCode != want {
		t.Fatalf("端口操作返回 %d，期望 %d，%s", res.StatusCode, want, raw)
	}
	return string(raw)
}

func TestUnifiedPorts(t *testing.T) {
	root := t.TempDir()
	s := portalNAS(t, root)
	handler := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, key := range []string{"X-Trim-Userid", "X-Trim-Isadmin", link.ShareHeader, "X-Forwarded-For", "X-FnGit-Desktop", "X-Real-Ip"} {
			if r.Header.Get(key) != "" {
				t.Errorf("泄露内部请求头 %s", key)
			}
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"local-model"}]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || string(body) != "message" || r.Header.Get("Authorization") != "Bearer sample" || r.Header.Get("Cookie") != "" {
				t.Error("模型请求内容或鉴权错误")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: first\n\n")
			w.(http.Flusher).Flush()
			fmt.Fprint(w, "data: [DONE]\n\n")
		case "/start":
			http.SetCookie(w, &http.Cookie{Name: "demo", Value: "one", Domain: "localhost"})
			w.Header().Set("Location", "http://"+r.Host+"/app?test=1")
			w.WriteHeader(302)
		default:
			fmt.Fprintf(w, "%s | %s", r.URL.RequestURI(), r.Header.Get("Cookie"))
		}
	}))
	defer handler.Close()
	port := handler.Listener.Addr().(*net.TCPAddr).Port
	add := fmt.Sprintf(`{"Action":"add","Port":%d,"Name":"模型测试"}`, port)
	changePort(t, s, "1001", fmt.Sprintf(`{"Action":"toggle","ID":"%s","Enabled":false}`, strings.Repeat("A", 26)), 404)
	for _, b := range []string{`{"Action":"add","Port":0}`, `{"Action":"add","Port":5666}`, `{"Action":"add","Port":65536}`, `{"Action":"add","Port":80,"Host":"other"}`, `{"Action":"add","Port":80}{}`} {
		changePort(t, s, "1000", b, 400)
	}
	changePort(t, s, "1000", add, 200)
	changePort(t, s, "1000", add, 409)
	if strings.Contains(changePort(t, s, "1001", "", 200), "模型测试") {
		t.Fatal("跨账号可见")
	}
	var saved struct{ Ports []struct{ ID string } }
	must(t, json.Unmarshal([]byte(changePort(t, s, "1000", "", 200)), &saved))
	if len(saved.Ports) != 1 {
		t.Fatal("规则未保存")
	}
	id := saved.Ports[0].ID
	if !strings.Contains(changePort(t, s, "1000", fmt.Sprintf(`{"Action":"probe","ID":"%s"}`, id), 200), `"Status":200`) {
		t.Fatal("本机检测失败")
	}
	// 更换内存实例后，首个请求直接使用原地址，无需重开 NAS 配置页。
	s.Close()
	s = portalNAS(t, root)
	pcHome := t.TempDir()
	_, pc := portalClient(t, s, "1000", pcHome)
	_, client := portalClient(t, s, "1000", t.TempDir())
	_, other := portalClient(t, s, "1001", t.TempDir())
	st := operate(t, pc, fmt.Sprintf(`{"action":"forward-add","name":"电脑测试","target":"%d"}`, port), 200)
	var pcID string
	for _, f := range st.Forwards {
		if f.Local {
			pcID = f.ID
		}
	}
	if pcID == "" {
		t.Fatal("电脑未发布")
	}
	rows := operate(t, client, `{"action":"forward-list"}`, 200).Forwards
	if len(rows) != 2 || len(operate(t, other, `{"action":"forward-list"}`, 200).Forwards) != 0 {
		t.Fatal("目录错误")
	}
	noRedirect := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, f := range rows {
		if f.NAS != (f.ID == id) || f.URL != client+"/f/"+f.ID {
			t.Fatal("服务来源或固定地址错误")
		}
		res, err := noRedirect.Get(other + "/f/" + f.ID)
		must(t, err)
		res.Body.Close()
		if res.StatusCode != 503 {
			t.Fatal("跨账号访问")
		}
		req, err := http.NewRequest("POST", f.URL+"/v1/chat/completions", strings.NewReader("message"))
		must(t, err)
		req.Header.Set("Authorization", "Bearer sample")
		req.Header.Set("Cookie", "secret=demo")
		req.Header.Set("X-Trim-Userid", "1001")
		req.Header.Set("X-FnGit-Desktop", "sample")
		req.Header.Set("X-Real-Ip", "sample")
		res, err = noRedirect.Do(req)
		must(t, err)
		reader := bufio.NewReader(res.Body)
		first, err := reader.ReadString('\n')
		must(t, err)
		rest, err := io.ReadAll(reader)
		must(t, err)
		res.Body.Close()
		if first != "data: first\n" || !strings.Contains(string(rest), "[DONE]") {
			t.Fatal("流式响应不完整")
		}
		u, err := url.Parse(f.WebURL)
		must(t, err)
		if u.Hostname() != strings.ToLower(f.ID)+".localhost" {
			t.Fatal("服务之间没有独立的网页域")
		}
		req, _ = http.NewRequest("GET", f.URL, nil)
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Dest", "document")
		res, err = noRedirect.Do(req)
		must(t, err)
		res.Body.Close()
		if res.StatusCode != 302 || res.Header.Get("Location") != f.WebURL {
			t.Fatal("浏览器导航没有转到独立站点")
		}
		site := func(path, origin string, want int) (http.Header, string) {
			req, _ := http.NewRequest("GET", client+path, nil)
			req.Host = u.Host
			req.Header.Set("Cookie", "demo=one")
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			res, err := noRedirect.Do(req)
			must(t, err)
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			must(t, err)
			if res.StatusCode != want {
				t.Fatalf("网页返回 %d 期望 %d 内容 %s", res.StatusCode, want, data)
			}
			return res.Header, string(data)
		}
		hdr, _ := site("/start", "", 302)
		if hdr.Get("Location") != "/app?test=1" || hdr.Get("Set-Cookie") != "demo=one" {
			t.Fatalf("网页重定向或会话错误 %v", hdr)
		}
		_, out := site("/assets/a%2Fb.js?x=1&x=2", "http://"+u.Host, 200)
		if out != "/assets/a%2Fb.js?x=1&x=2 | demo=one" {
			t.Fatalf("资源路径错误 %s", out)
		}
		site("/api", "https://other.invalid", 403)
	}
	toggle := func(enabled bool) {
		changePort(t, s, "1000", fmt.Sprintf(`{"Action":"toggle","ID":"%s","Enabled":%t}`, id, enabled), 200)
	}
	for _, enabled := range []bool{false, true} {
		toggle(enabled)
		res, err := noRedirect.Get(client + "/f/" + id + "/v1/models")
		must(t, err)
		res.Body.Close()
		if (res.StatusCode == 200) != enabled {
			t.Fatal("暂停或恢复未生效")
		}
	}
	changePort(t, s, "1000", fmt.Sprintf(`{"Action":"remove","ID":"%s"}`, id), 200)
	res, err := noRedirect.Get(client + "/f/" + id)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 503 {
		t.Fatal("移除后端口仍可用")
	}
}

func TestUnifiedPauseCancels(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	stopped := make(chan struct{})
	handler := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: begin\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(8 * time.Second):
		}
	}))
	defer handler.Close()
	changePort(t, s, "1000", fmt.Sprintf(`{"Action":"add","Port":%d}`, handler.Listener.Addr().(*net.TCPAddr).Port), 200)
	_, base := portalClient(t, s, "1000", t.TempDir())
	row := operate(t, base, `{"action":"forward-list"}`, 200).Forwards[0]
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", row.URL+"/events", nil)
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	must(t, err)
	if line != "data: begin\n" {
		t.Fatal("未及时收到首条事件")
	}
	changePort(t, s, "1000", fmt.Sprintf(`{"Action":"toggle","ID":"%s","Enabled":false}`, row.ID), 200)
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("暂停未取消已建立请求")
	}
}

func TestUnifiedSharedRate(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	update, _ := http.NewRequest("POST", s.URL+link.GatewayBase+"/v1/bandwidth", strings.NewReader(`{"Rate":160}`))
	update.Header.Set("X-Trim-Userid", "1000")
	update.Header.Set("X-FnGit-Origin", s.URL)
	update.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(update)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal("未设置限速")
	}
	const size = 192 << 10
	handler := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: ready\n\n")
			return
		}
		_, _ = w.Write(make([]byte, size))
	}))
	defer handler.Close()
	port := handler.Listener.Addr().(*net.TCPAddr).Port
	changePort(t, s, "1000", fmt.Sprintf(`{"Action":"add","Port":%d}`, port), 200)
	_, pc := portalClient(t, s, "1000", t.TempDir())
	_, client := portalClient(t, s, "1000", t.TempDir())
	operate(t, pc, fmt.Sprintf(`{"action":"forward-add","target":"%d"}`, port), 200)
	rows := operate(t, client, `{"action":"forward-list"}`, 200).Forwards
	if len(rows) != 2 || rows[0].NAS == rows[1].NAS {
		t.Fatal("未获得两种服务")
	}
	httpClient := http.Client{Timeout: 10 * time.Second}
	done := make(chan error, 2)
	started := make(chan struct{}, 2)
	start := time.Now()
	for _, row := range rows {
		go func() {
			res, err := httpClient.Get(row.URL + "/bulk")
			started <- struct{}{}
			if err == nil {
				defer res.Body.Close()
				var n int64
				n, err = io.Copy(io.Discard, res.Body)
				if n != size || res.StatusCode != 200 {
					err = fmt.Errorf("传输不完整 %d %v", n, err)
				}
			}
			done <- err
		}()
	}
	<-started
	<-started
	tick := time.Now()
	res, err = httpClient.Get(rows[0].URL + "/stream")
	must(t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	must(t, err)
	latency := time.Since(tick)
	if string(data) != "data: ready\n\n" || len(done) != 0 {
		t.Error("事件流未在大响应结束前到达")
	}
	for range rows {
		must(t, <-done)
	}
	elapsed := time.Since(start)
	// 两个响应各免前 32 KiB。其余 320 KiB 共用 160 KiB/s，预留调度和写入误差。
	if elapsed < 1800*time.Millisecond {
		t.Fatalf("总传输时间 %v，疑似没有共用额度", elapsed)
	}
	t.Logf("飞牛与电脑各 192 KiB 共耗时 %s，期间模型事件耗时 %s", elapsed.Round(time.Millisecond), latency.Round(time.Millisecond))
}
