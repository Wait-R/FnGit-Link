//go:build windows && desktoptest

package client

import (
	"bytes"
	"context"
	"fmt"
	"net"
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
)

// 仅在已构建 Windows 助手并指定 desktoptest 标签时运行。隔离 WebView2 配置，不读取真实账号。
func TestWindowsDesktop(t *testing.T) {
	root := t.TempDir()
	g := gateway.New(root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Trim-Userid", "1000")
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<!doctype html><title>本机测试</title>")
			return
		}
		g.ServeHTTP(w, r)
	}))
	defer srv.Close()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "HEAD" && r.URL.Path == "/":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "GET" && r.URL.Path == "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"fixture"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer model.Close()
	post := func(path, body string) {
		req := httptest.NewRequest("POST", srv.URL+link.Base+"/v1/"+path, strings.NewReader(body))
		req.Header.Set("Origin", srv.URL)
		req.Header.Set("X-FnGit-Origin", srv.URL)
		req.Header.Set("X-Trim-Userid", "1000")
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(path, "asset?") {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	post("repositories", `{"Name":"Orchid","Action":"create","Readme":true}`)
	tag := exec.Command("git", "-C", filepath.Join(root, "1000", "Orchid.git"), "tag", "v1")
	must(t, tag.Run())
	post("repository", `{"Name":"Orchid","Action":"release","Tag":"v1"}`)
	for _, file := range []string{"first.bin", "second.bin"} {
		post("asset?name=Orchid&tag=v1&file="+file, file)
	}
	exe, err := filepath.Abs(filepath.Join("..", "..", "dist", "FnGit-Link.exe"))
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-selftest", "-port", strconv.Itoa(freePort(t)))
	cmd.Env = append(os.Environ(), "FNGIT_TEST_PORT="+strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port), "FNGIT_TEST_TASKS=1", "FNGIT_TEST_MODEL="+strconv.Itoa(model.Listener.Addr().(*net.TCPAddr).Port))
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Windows 桌面自检失败 %v %s", err, bytes.TrimSpace(out))
	}
	t.Log("Windows WebView2 配对、真实克隆、连接诊断、双附件保存、HTTP 和模型检测、断线重连与链接恢复自检通过")
}
