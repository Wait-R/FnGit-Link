//go:build windows && desktoptest

package client

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fngitlink/internal/gateway"
	"fngitlink/internal/link"
	"github.com/coder/websocket"
)

// 仅在已构建 Windows 助手并指定 desktoptest 标签时运行。隔离 WebView2 配置，不读取真实账号。
func TestWindowsDesktop(t *testing.T) {
	runDesktopFixture(t, false)
}
func TestUnifiedWindowsDesktop(t *testing.T) {
	runDesktopFixture(t, true)
}
func runDesktopFixture(t *testing.T, unified bool) {
	root := t.TempDir()
	var g *gateway.Gateway
	binary := "FnGit-Link.exe"
	if unified {
		binary = "FnGateway.exe"
		g = gateway.NewUnified(root, "#1000")
	} else {
		g = gateway.New(root)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case unified && r.Method == "GET" && r.URL.Path == "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><title>loading</title><script>
            const socket = new WebSocket('ws://'+location.host+'/socket')
            socket.onopen=()=>socket.send('ping')
            socket.onmessage=async event=>{
              const response=await fetch('/v1/models')
              if(event.data==='ping' && response.ok && (await response.json()).data[0].id==='fixture')document.title='passed'
              socket.close()
            }
            </script>`)
		case unified && r.URL.Path == "/socket":
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer socket.CloseNow()
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			typ, data, err := socket.Read(ctx)
			if err == nil {
				err = socket.Write(ctx, typ, data)
			}
			if err != nil {
				t.Error(err)
			}
		case r.Method == "HEAD" && r.URL.Path == "/":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "GET" && r.URL.Path == "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"fixture"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer model.Close()
	exe, err := filepath.Abs(filepath.Join("..", "..", "dist", binary))
	must(t, err)
	var complete atomic.Bool
	var upgrades, sessionChecks atomic.Int32
	var expire atomic.Bool
	var firstVisit atomic.Int64
	var page string
	var bindPort int
	if unified {
		raw, err := os.ReadFile(filepath.Join("..", "..", "standalone", "windows-version.txt"))
		must(t, err)
		must(t, g.LoadHelpers(filepath.Dir(exe), strings.TrimSpace(string(raw))))
		// 在与管理页不同的端口上回显任意二进制，供真实 Windows 进程做映射和重连测试。
		echo, err := net.Listen("tcp4", "127.0.0.1:0")
		must(t, err)
		defer echo.Close()
		go func() {
			for {
				conn, err := echo.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) { defer c.Close(); io.Copy(c, c) }(conn)
			}
		}()
		bindPort = freePort(t)
		user := httptest.NewRequest("GET", link.GatewayBase+"/v1/session", nil)
		user.Header.Set("X-Trim-Userid", "1002")
		user.Header.Set("X-Trim-Username", "同事")
		g.ServeHTTP(httptest.NewRecorder(), user)
		fixture, err := os.ReadFile("testdata/portal.html")
		must(t, err)
		page = strings.NewReplacer("__CLIENT_VERSION__", strings.TrimSpace(string(raw)), "__PORT__", strconv.Itoa(model.Listener.Addr().(*net.TCPAddr).Port), "__TCP__", strconv.Itoa(echo.Addr().(*net.TCPAddr).Port)).Replace(string(fixture))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Trim-Userid", "1000")
		if unified {
			// 模拟登录 Windows 时网络尚未就绪，页面脚本运行前导航已经失败。
			if r.URL.Path == "/" && !complete.Load() {
				firstVisit.CompareAndSwap(0, time.Now().UnixMilli())
				if time.Since(time.UnixMilli(firstVisit.Load())) < 2*time.Second {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					conn.Close()
					return
				}
			}
			r.Header.Set("X-Trim-Isadmin", "true")
			r.Header.Set("X-Trim-Username", "工作账号")
			// 第二次配对拒绝升级，确认真实桌面端能回退到同一账号的 HTTP 通道。
			if r.URL.Path == link.GatewayBase+"/link" && upgrades.Add(1) > 1 {
				http.Error(w, "模拟不支持升级的反向代理", 502)
				return
			}
			if r.URL.Path == "/test-expire" && complete.Load() {
				expire.Store(true)
				w.WriteHeader(204)
				return
			}
			if r.URL.Path == "/test-renew" && expire.Load() {
				expire.Store(false)
				w.WriteHeader(204)
				return
			}
			if expire.Load() && (r.URL.Path == link.GatewayBase+"/v1/session" || strings.HasPrefix(r.URL.Path, link.GatewayBase+"/bridge/")) {
				http.Error(w, "请重新登录", 401)
				return
			}
			if r.URL.Path == link.GatewayBase+"/v1/session" && sessionChecks.Add(1) == 1 {
				w.Header().Set("Content-Type", "text/plain")
				fmt.Fprintln(w, "invalid token")
				return
			}
			if !complete.Load() {
				switch r.URL.Path {
				case "/":
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprint(w, page)
					return
				case "/test-done":
					status, _ := io.ReadAll(io.LimitReader(r.Body, 300))
					if string(status) != "OK" {
						t.Errorf("飞牛配置页测试失败 %s", status)
					}
					complete.Store(true)
					w.WriteHeader(204)
					return
				case link.GatewayBase + "/v1/session":
					http.Error(w, "等待页面测试", 503)
					return
				}
			}
		}
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<!doctype html><title>本机测试</title>")
			return
		}
		g.ServeHTTP(w, r)
	}))
	defer srv.Close()
	if !unified {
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
	}
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-selftest", "-port", strconv.Itoa(freePort(t)))
	cmd.Env = append(os.Environ(), "FNGIT_TEST_PORT="+strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port), "FNGIT_TEST_TASKS=1", "FNGIT_TEST_MODEL="+strconv.Itoa(model.Listener.Addr().(*net.TCPAddr).Port))
	if unified {
		cmd.Env = append(cmd.Env, "FNGATEWAY_TEST_BIND="+strconv.Itoa(bindPort))
	}
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Windows 桌面自检失败 %v %s", err, bytes.TrimSpace(out))
	}
	if unified {
		if !complete.Load() {
			t.Fatal("配置页未完成测试")
		}
		t.Log("独立网关 WebView2 启动断网恢复、单次失效确认、持续失效、自动续接、主动断开、持久化、端口校验、搜索、置顶、更多操作定位与刷新、托盘菜单、服务检查、改名、流量、限时授权、TCP 推荐与映射、网页代理及备用通道恢复通过")
		return
	}
	t.Log("Windows WebView2 配对、真实克隆、连接诊断、双附件保存、HTTP 和模型检测、断线重连与链接恢复自检通过")
}
