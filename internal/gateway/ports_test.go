package gateway

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fngitlink/internal/link"
)

func TestUnifiedAccess(t *testing.T) {
	root := t.TempDir()
	g := NewUnified(root, "#1000")
	call := func(path, admin, body string, code int, change func(*http.Request)) {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, link.GatewayBase+path, strings.NewReader(body))
		req.Header.Set("X-Trim-Userid", "1000")
		req.Header.Set("X-Trim-Isadmin", admin)
		req.Header.Set("Origin", "https://test.invalid")
		req.Header.Set("X-FnGit-Origin", "https://test.invalid")
		req.Header.Set("Content-Type", "application/json")
		if change != nil {
			change(req)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != code {
			t.Errorf("%s 返回 %d，期望 %d", path, w.Code, code)
		}
	}
	for _, p := range []string{"/v1/storage", "/v1/sync", "/v1/repositories", "/git/probe.git", "/workspace.js", "/f/test", "/web/test"} {
		call(p, "true", "", 404, nil)
	}
	for _, h := range []string{"X-Trim-Userid", "X-Trim-Isadmin", "X-FnGit-Origin", "Origin"} {
		code := 403
		if h == "X-Trim-Userid" {
			code = 401
		}
		call("/v1/ports", "true", `{"Action":"add","Port":8080}`, code, func(r *http.Request) { r.Header.Add(h, r.Header.Get(h)) })
	}
	call("/v1/ports", "true", `{"Action":"add","Port":8080}`, 403, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
	call("/v1/bandwidth", "false", `{"Rate":160}`, 403, nil)
	call("/v1/bandwidth", "true", `{"Rate":160}`, 200, nil)
	if NewUnified(root, "#1000").pace.Rate() != 160 {
		t.Fatal("全局限速未恢复")
	}
	var group sync.WaitGroup
	results := make(chan int, 12)
	for range cap(results) {
		group.Go(func() {
			req := httptest.NewRequest("POST", link.GatewayBase+"/v1/ports", strings.NewReader(`{"Action":"add","Port":8080}`))
			req.Header.Set("X-Trim-Userid", "1000")
			req.Header.Set("X-Trim-Isadmin", "true")
			req.Header.Set("X-FnGit-Origin", "https://test.invalid")
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			g.ServeHTTP(w, req)
			results <- w.Code
		})
	}
	group.Wait()
	close(results)
	success := 0
	for code := range results {
		if code == 200 {
			success++
		} else if code != 409 {
			t.Errorf("重复发布状态码 %d", code)
		}
	}
	if success != 1 {
		t.Fatal("并发发布未保持唯一")
	}
	// 普通用户可以管理自己创建的 NAS 端口，但不能修改全局限速。
	req := httptest.NewRequest("GET", link.GatewayBase+"/v1/ports", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "8080") {
		t.Fatal("普通用户的个人端口丢失")
	}
	file := filepath.Join(root, "1000", portFile)
	for _, broken := range []string{"[", `[{"Port":5666}]`, `[]{}`} {
		if err := os.WriteFile(file, []byte(broken), 0600); err != nil {
			t.Fatal(err)
		}
		g = NewUnified(root, "#1000")
		call("/v1/ports", "true", `{"Action":"add","Port":7777}`, 500, nil)
		if raw, _ := os.ReadFile(file); string(raw) != broken {
			t.Fatal("已损坏的配置被覆盖")
		}
	}
}

func TestUnifiedLegacyOwnership(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "1001")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// 0.1.0 的旧文件没有 TCP 和分享元数据。
	raw := []byte(`[{"ID":"AAAAAAAAAAAAAAAAAAAAAAAAAA","Name":"已有网站","Port":8123,"Enabled":true}]`)
	file := filepath.Join(dir, portFile)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	g := NewUnified(root, "安装用户")
	view := func(uid, name, admin string) portDashboard {
		t.Helper()
		r := httptest.NewRequest("GET", link.GatewayBase+"/v1/ports", nil)
		r.Header.Set("X-Trim-Userid", uid)
		r.Header.Set("X-Trim-Username", name)
		r.Header.Set("X-Trim-Isadmin", admin)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		var v portDashboard
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal("获取个人列表失败")
		}
		return v
	}
	other := view("1003", "另一管理员", "true")
	if other.Admin || len(other.Ports) != 0 {
		t.Fatal("首访用户取得安装权限或看到了别人的规则")
	}
	v := view("1001", "个人账号", "false")
	if len(v.Ports) != 1 || v.Ports[0].TCP || !v.Ports[0].Enabled || v.Ports[0].ID != strings.Repeat("A", 26) {
		t.Fatal("旧规则未按 HTTP 恢复")
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != string(raw) {
		t.Fatal("读取时改写了旧数据")
	}
	if !view("1000", "安装用户", "true").Admin {
		t.Fatal("安装账号没有绑定")
	}
	g = NewUnified(root, "另一管理员")
	if !view("1000", "安装用户改名", "true").Admin || view("1003", "另一管理员", "true").Admin {
		t.Fatal("升级后归属丢失")
	}
	if view("1000", "安装用户改名", "false").Admin {
		t.Fatal("降权后仍可调整全局设置")
	}
}

func TestUnifiedPollDisconnect(t *testing.T) {
	g := NewUnified(t.TempDir(), "#1000")
	client, server := net.Pipe()
	defer server.Close()
	defer client.Close()
	c := &channel{pipe: client, origin: "https://test.invalid", uid: "1001"}
	id := strings.Repeat("B", 26)
	g.sessions[id] = c
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := httptest.NewRequest("POST", link.GatewayBase+"/bridge/recv", nil).WithContext(ctx)
	r.Header.Set("X-FnGit-Origin", c.origin)
	r.Header.Set("X-FnGit-Channel", id)
	done := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		g.bridge(w, r, c.uid, "recv")
		done <- w.Code
	}()
	cancel()
	select {
	case code := <-done:
		if code != 410 {
			t.Fatalf("取消长轮询状态码 %d", code)
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.sessions[id] != nil {
			t.Fatal("取消后仍留有通道")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后仍在等待长轮询超时")
	}
}
