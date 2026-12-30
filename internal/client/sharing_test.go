package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fngitlink/internal/link"
)

func shareAction(t *testing.T, s *httptest.Server, user, action, id, target string, want int) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"Action": action, "ID": id, "Recipient": target})
	r, _ := http.NewRequest("POST", s.URL+link.GatewayBase+"/v1/share", bytes.NewReader(body))
	r.Header.Set("X-Trim-Userid", user)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-FnGit-Origin", s.URL)
	r.Header.Set("Origin", s.URL)
	res, err := s.Client().Do(r)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != want {
		msg, _ := io.ReadAll(res.Body)
		t.Fatalf("%s %d 预期 %d %s", action, res.StatusCode, want, msg)
	}
}
func serviceList(t *testing.T, base string) Status {
	return operate(t, base, `{"Action":"forward-list"}`, 200)
}

func TestUnifiedShareHTTP(t *testing.T) {
	root := t.TempDir()
	s := portalNAS(t, root)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/next", 302)
			return
		}
		fmt.Fprint(w, "allowed")
	}))
	defer app.Close()
	port := app.Listener.Addr().(*net.TCPAddr).Port
	add := fmt.Sprintf(`{"Action":"add","Port":%d,"Name":"私人连接"}`, port)
	changePort(t, s, "1001", add, 200)
	changePort(t, s, "1000", fmt.Sprintf(`{"Action":"add","Port":%d,"Name":"同端口不同账号"}`, port), 200)
	_, own := portalClient(t, s, "1001", t.TempDir())
	_, guest := portalClient(t, s, "1002", t.TempDir())
	_, other := portalClient(t, s, "1000", t.TempDir())
	id := serviceList(t, own).Forwards[0].ID
	if len(serviceList(t, guest).Forwards) != 0 || len(serviceList(t, other).Forwards) != 1 {
		t.Fatal("跨账号可见")
	}
	shareAction(t, s, "1001", "share", id, "#1002", 200)
	shareAction(t, s, "1001", "share", id, "#1002", 409)
	rows := serviceList(t, guest).Forwards
	if len(rows) != 1 || rows[0].SharedBy == "" || id == rows[0].ID {
		t.Fatal("未生成接收人专属地址")
	}
	alias := rows[0].ID
	for _, addr := range []string{guest + "/f/" + id, other + "/f/" + alias} {
		r, e := http.Get(addr)
		must(t, e)
		r.Body.Close()
		if r.StatusCode != 503 {
			t.Fatal("无授权可访问")
		}
	}
	for _, key := range []string{alias, id} {
		shareAction(t, s, "1002", "share", key, "#1000", 403)
		shareAction(t, s, "1002", "revoke", key, "", 403)
		changePort(t, s, "1002", fmt.Sprintf(`{"Action":"remove","ID":"%s"}`, key), 404)
		changePort(t, s, "1002", fmt.Sprintf(`{"Action":"toggle","ID":"%s","Enabled":false}`, key), 404)
	}
	s.Close()
	s = portalNAS(t, root)
	_, guest = portalClient(t, s, "1002", t.TempDir())
	rows = serviceList(t, guest).Forwards
	if len(rows) != 1 || rows[0].ID != alias {
		t.Fatal("重启后授权丢失")
	}
	r, e := http.Get(rows[0].URL + "/redirect")
	must(t, e)
	body, e := io.ReadAll(r.Body)
	must(t, e)
	r.Body.Close()
	if string(body) != "allowed" || !strings.HasSuffix(r.Request.URL.Path, "/"+alias+"/next") {
		t.Fatal("分享地址跳转失败")
	}
	shareAction(t, s, "1001", "revoke", alias, "", 200)
	r, e = http.Get(rows[0].URL)
	must(t, e)
	r.Body.Close()
	if r.StatusCode != 503 || len(serviceList(t, guest).Forwards) != 0 {
		t.Fatal("撤销后仍可访问")
	}
}

func TestUnifiedPortInputs(t *testing.T) {
	c := NewUnified("127.0.0.1:19560")
	defer c.Close()
	for input, want := range map[string]string{"3000:3000": "3000", "8080:80": "8080", " 8080 ： 80 ": "8080", "127.0.0.1:3000": "3000", "1234": "1234"} {
		got, e := c.target(input)
		if e != nil || got != "127.0.0.1:"+want {
			t.Errorf("端口解析失败 %q", input)
		}
	}
	for _, bad := range []string{"0:80", "8080:65536", "19560:80", "80:0", "80:90:100", "10.0.0.2:8080"} {
		if _, e := c.target(bad); e == nil {
			t.Errorf("意外接受端口 %q", bad)
		}
	}
}
func TestUnifiedTCP(t *testing.T) {
	for _, nas := range []bool{true, false} {
		t.Run(map[bool]string{true: "飞牛", false: "Windows"}[nas], func(t *testing.T) {
			s := portalNAS(t, t.TempDir())
			_, own := portalClient(t, s, "1001", t.TempDir())
			user, base := portalClient(t, s, "1002", t.TempDir())
			ln, e := net.Listen("tcp4", "127.0.0.1:0")
			must(t, e)
			defer ln.Close()
			go func() {
				for {
					conn, e := ln.Accept()
					if e != nil {
						return
					}
					go func(c net.Conn) { defer c.Close(); io.Copy(c, c); c.Write([]byte("end")) }(conn)
				}
			}()
			port := ln.Addr().(*net.TCPAddr).Port
			if nas {
				changePort(t, s, "1001", fmt.Sprintf(`{"Action":"add","TCP":true,"Port":%d}`, port), 200)
			} else {
				operate(t, own, fmt.Sprintf(`{"Action":"forward-add","TCP":true,"Target":"%d:80"}`, port), 200)
			}
			id := serviceList(t, own).Forwards[0].ID
			shareAction(t, s, "1001", "share", id, "#1002", 200)
			st := serviceList(t, base)
			if len(st.Forwards) != 1 || !st.Forwards[0].TCP || st.Forwards[0].WebURL != "" {
				t.Fatal("TCP 类型或权限错误")
			}
			alias := st.Forwards[0].ID
			mapTo := func(n, code int) Status {
				return operate(t, base, fmt.Sprintf(`{"Action":"map-port","ID":"%s","Generation":%d,"Port":%d}`, alias, st.Generation, n), code)
			}
			mapTo(port, 400)
			local := freePort(t)
			if !mapTo(local, 200).Forwards[0].Bound {
				t.Fatal("本机未监听")
			}
			connect := func() *net.TCPConn {
				c, e := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", local), time.Second)
				must(t, e)
				c.SetDeadline(time.Now().Add(6 * time.Second))
				return c.(*net.TCPConn)
			}
			mapTo(port, 400)
			if serviceList(t, base).Forwards[0].MappedPort != local {
				t.Fatal("端口冲突导致原映射丢失")
			}
			for _, finish := range []bool{true, false} {
				c := connect()
				defer c.Close()
				data := bytes.Repeat([]byte{0, 255, 23, 45}, 36000)
				_, e = c.Write(data)
				must(t, e)
				out := make([]byte, len(data))
				_, e = io.ReadFull(c, out)
				must(t, e)
				if !bytes.Equal(data, out) {
					t.Fatal("二进制数据损坏")
				}
				if finish {
					must(t, c.CloseWrite())
					tail, e := io.ReadAll(c)
					must(t, e)
					if string(tail) != "end" {
						t.Fatal("半关闭丢失服务端尾部数据")
					}
					user.actions.Lock()
					user.fwd.bindings[alias].stop()
					delete(user.fwd.bindings, alias)
					user.loadDevice()
					user.actions.Unlock()
					if !serviceList(t, base).Forwards[0].Bound {
						t.Fatal("未恢复本地映射")
					}
				} else {
					shareAction(t, s, "1001", "revoke", alias, "", 200)
					c.SetReadDeadline(time.Now().Add(3 * time.Second))
					_, e = c.Read(out)
					if e == nil {
						t.Fatal("撤销后仍可访问")
					}
					if ne, ok := e.(net.Error); ok && ne.Timeout() {
						t.Fatal("未切断现有连接")
					}
					mapTo(0, 200)
				}
			}
		})
	}
}
