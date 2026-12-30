package gateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"fngitlink/internal/link"
)

func TestUnifiedAccess(t *testing.T) {
	root := t.TempDir()
	g := NewUnified(root)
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
	if NewUnified(root).pace.Rate() != 160 {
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
	// 账号权限收回后即便使用原来的账号标识，也不应看见之前的 NAS 服务。
	req := httptest.NewRequest("GET", link.GatewayBase+"/v1/ports", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), "8080") {
		t.Fatal("权限降低后仍能看见端口")
	}
	file := filepath.Join(root, "1000", portFile)
	for _, broken := range []string{"[", `[{"Port":5666}]`, `[]{}`} {
		if err := os.WriteFile(file, []byte(broken), 0600); err != nil {
			t.Fatal(err)
		}
		g = NewUnified(root)
		call("/v1/ports", "true", `{"Action":"add","Port":7777}`, 500, nil)
		if raw, _ := os.ReadFile(file); string(raw) != broken {
			t.Fatal("已损坏的配置被覆盖")
		}
	}
}
