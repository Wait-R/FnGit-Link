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

// 电脑提供端走桌面分享接口。撤销后，旧链接和运行中的流都必须失效。
func TestUnifiedDesktopShareLifecycle(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	_, owner := portalClient(t, s, "1001", t.TempDir())
	_, guest := portalClient(t, s, "1002", t.TempDir())
	_, other := portalClient(t, s, "1003", t.TempDir())
	closed := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: ok\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(closed)
			case <-time.After(6 * time.Second):
			}
			return
		}
		fmt.Fprint(w, r.URL.RequestURI())
	}))
	defer app.Close()
	st := operate(t, owner, fmt.Sprintf(`{"action":"forward-add","target":"%d"}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	id := st.Forwards[0].ID
	act := func(base, op, key, to string, gen uint64, code int) Status {
		return operate(t, base, fmt.Sprintf(`{"action":%q,"id":%q,"target":%q,"generation":%d}`, op, key, to, gen), code)
	}
	act(owner, "share", id, "#1001", st.Generation, 400)
	act(owner, "share", id, "#1002", st.Generation+1, 400)
	act(owner, "share", id, "#1002", st.Generation, 200)
	received := serviceList(t, guest)
	if len(received.Forwards) != 1 || len(serviceList(t, other).Forwards) != 0 {
		t.Fatal("接收者目录不正确")
	}
	row := received.Forwards[0]
	act(guest, "share", row.ID, "#1003", received.Generation, 400)
	act(guest, "revoke", row.ID, "", received.Generation, 400)
	check := func(address string, want int) {
		const path = "/folder/a%2Fb?tag=1&tag=2"
		r, e := (&http.Client{Timeout: 5 * time.Second}).Get(address + path)
		must(t, e)
		defer r.Body.Close()
		data, e := io.ReadAll(r.Body)
		must(t, e)
		if r.StatusCode != want || want == 200 && string(data) != path {
			t.Fatalf("转发状态或路径不符 %d %q", r.StatusCode, data)
		}
	}
	check(row.URL, 200)
	r, e := (&http.Client{Timeout: 8 * time.Second}).Get(row.URL + "/stream")
	must(t, e)
	defer r.Body.Close()
	buf := make([]byte, len("data: ok\n\n"))
	_, e = io.ReadFull(r.Body, buf)
	must(t, e)
	if string(buf) != "data: ok\n\n" {
		t.Fatal("未收到流式首条事件")
	}
	act(owner, "revoke", row.ID, "", st.Generation, 200)
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("撤销后电脑端仍在传输")
	}
	act(owner, "share", id, "#1002", st.Generation, 200)
	again := serviceList(t, guest)
	if len(again.Forwards) != 1 || again.Forwards[0].ID == row.ID {
		t.Fatal("再次分享没有更换标识")
	}
	check(row.URL, 503)
	check(again.Forwards[0].URL, 200)
	operate(t, owner, fmt.Sprintf(`{"action":"forward-delete","id":%q}`, id), 200)
	if len(serviceList(t, guest).Forwards) != 0 || len(serviceList(t, owner).Outgoing) != 0 {
		t.Fatal("移除服务后仍保留授权")
	}
}

// 共用一个访问端及其配置目录，覆盖断线、换账号、抢占端口和离线撤销。
func TestUnifiedSharedTCPReconnect(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "回显成功")
	}))
	defer app.Close()
	changePort(t, s, "1001", fmt.Sprintf(`{"Action":"add","Port":%d,"TCP":true}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	_, owner := portalClient(t, s, "1001", t.TempDir())
	c, base := portalClient(t, s, "1002", t.TempDir())
	shareAction(t, s, "1001", "share", serviceList(t, owner).Forwards[0].ID, "#1002", 200)
	st := serviceList(t, base)
	id := st.Forwards[0].ID
	local := freePort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", local)
	input := fmt.Sprintf(`{"action":"map-port","id":%q,"port":%d,"generation":%d}`, id, local, st.Generation)
	if !operate(t, base, input, 200).Forwards[0].Bound {
		t.Fatal("映射未建立")
	}
	disconnect := func() { operate(t, base, `{"action":"disconnect"}`, 200) }
	login := func(uid string) Status {
		connectTestPeer(t, c, base, s.URL, uid, nil)
		return serviceList(t, base)
	}
	disconnect()
	if other := login("1003"); len(other.Forwards) != 0 {
		t.Fatal("切换账号后仍有上一账号的映射")
	}
	occupied, e := net.Listen("tcp4", addr)
	must(t, e)
	defer occupied.Close()
	disconnect()
	st = login("1002")
	if len(st.Forwards) != 1 || st.Forwards[0].Bound || st.Forwards[0].MappedPort != local || st.Warning == "" {
		t.Fatal("重连时端口被占用，未保留映射和提示")
	}
	operate(t, base, input, 400)
	must(t, occupied.Close())
	st = serviceList(t, base)
	if !st.Forwards[0].Bound || st.Warning != "" {
		t.Fatal("端口释放后刷新未恢复监听")
	}
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	r, e := client.Get("http://" + addr + "/")
	must(t, e)
	data, e := io.ReadAll(r.Body)
	r.Body.Close()
	must(t, e)
	if string(data) != "回显成功" {
		t.Fatal("恢复后 TCP 数据异常")
	}
	disconnect()
	shareAction(t, s, "1001", "revoke", id, "", 200)
	st = login("1002")
	if len(st.Forwards) != 1 || st.Forwards[0].Bound || st.Forwards[0].Online || st.Forwards[0].MappedPort != local {
		t.Fatal("离线撤销后只能保留未监听的本机设置")
	}
	if conn, err := net.DialTimeout("tcp4", addr, time.Second); err == nil {
		conn.Close()
		t.Fatal("撤销后端口仍在监听")
	}
	st = operate(t, base, fmt.Sprintf(`{"action":"map-port","id":%q,"port":0,"generation":%d}`, id, st.Generation), 200)
	if len(st.Forwards) != 0 {
		t.Fatal("解除离线映射失败")
	}
}

// 授权撤销后用户仍保留原本机端口。重新分享会生成新标识，必须显式确认替换。
func TestUnifiedReplaceOfflineMapping(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer app.Close()
	changePort(t, s, "1001", fmt.Sprintf(`{"Action":"add","Port":%d,"TCP":true}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	_, owner := portalClient(t, s, "1001", t.TempDir())
	guest, base := portalClient(t, s, "1002", t.TempDir())
	source := serviceList(t, owner).Forwards[0].ID
	grant := func() string {
		shareAction(t, s, "1001", "share", source, "#1002", 200)
		for _, row := range serviceList(t, base).Forwards {
			if row.Online && row.SharedBy != "" {
				return row.ID
			}
		}
		t.Fatal("未收到新分享")
		return ""
	}
	revoke := func(key string) { shareAction(t, s, "1001", "revoke", key, "", 200) }
	previous := grant()
	port := freePort(t)
	st := serviceList(t, base)
	apply := func(id, replace string, gen uint64, want int) Status {
		return operate(t, base, fmt.Sprintf(`{"action":"map-port","id":%q,"port":%d,"generation":%d,"replaceID":%q}`, id, port, gen, replace), want)
	}
	if !apply(previous, "", st.Generation, 200).Forwards[0].Bound {
		t.Fatal("未监听原映射")
	}
	revoke(previous)
	id := grant()
	if id == previous {
		t.Fatal("授权标识复用")
	}
	// 取消、使用过期的窗口或错误标识，都不能改变本机端口设置。
	apply(id, "", st.Generation, 400)
	apply(id, previous, st.Generation+1, 400)
	apply(id, id, st.Generation, 400)
	apply(id, strings.Repeat("C", 26), st.Generation, 400)
	// 本地列表还显示在线，但对方在确认前撤销了新授权。
	revoke(id)
	apply(id, previous, st.Generation, 400)
	id = grant()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	occupied, err := net.Listen("tcp4", addr)
	must(t, err)
	defer occupied.Close()
	apply(id, previous, st.Generation, 400)
	must(t, occupied.Close())
	assertMapping := func(key string, bound bool) {
		t.Helper()
		count := 0
		for _, row := range serviceList(t, base).Forwards {
			if row.MappedPort != 0 {
				count++
				if row.ID != key || row.MappedPort != port || row.Bound != bound {
					t.Fatal("映射不符")
				}
			}
		}
		if count != 1 {
			t.Fatalf("期待一条映射，得到 %d 条", count)
		}
	}
	assertMapping(previous, false)
	apply(id, previous, st.Generation, 200)
	assertMapping(id, true)
	operate(t, base, `{"action":"disconnect"}`, 200)
	connectTestPeer(t, guest, base, s.URL, "1002", nil)
	assertMapping(id, true)
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	r, e := client.Get("http://" + addr + "/")
	must(t, e)
	defer r.Body.Close()
	data, e := io.ReadAll(r.Body)
	must(t, e)
	if string(data) != "ok" {
		t.Fatal("替换后原端口不通")
	}
}

// 占用相同端口的旧服务在弹窗期间恢复时，以最新的飞牛目录为准。
func TestUnifiedReplaceChecksLiveDirectory(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	_, base := portalClient(t, s, "1001", t.TempDir())
	a, b := httptest.NewServer(http.NotFoundHandler()), httptest.NewServer(http.NotFoundHandler())
	defer a.Close()
	defer b.Close()
	for _, app := range []*httptest.Server{a, b} {
		changePort(t, s, "1001", fmt.Sprintf(`{"Action":"add","Port":%d,"TCP":true}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	}
	st := serviceList(t, base)
	original, next := st.Forwards[0].ID, st.Forwards[1].ID
	port := freePort(t)
	apply := func(id, replace string, code int) {
		operate(t, base, fmt.Sprintf(`{"action":"map-port","id":%q,"port":%d,"generation":%d,"replaceID":%q}`, id, port, st.Generation, replace), code)
	}
	apply(original, "", 200)
	apply(next, original, 400)
	toggle := func(enable bool) {
		changePort(t, s, "1001", fmt.Sprintf(`{"action":"toggle","id":%q,"enabled":%t}`, original, enable), 200)
	}
	toggle(false)
	if rows := serviceList(t, base).Forwards; len(rows) != 2 || rows[1].Bound {
		t.Fatal("暂停未释放监听")
	}
	toggle(true)
	apply(next, original, 400)
	for _, row := range serviceList(t, base).Forwards {
		if row.ID == original && row.Bound && row.MappedPort == port {
			return
		}
	}
	t.Fatal("重上线的服务未保留原端口")
}
