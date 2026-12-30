package client

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func ruleChange(t *testing.T, base, id, fields string, code int) Status {
	t.Helper()
	st := serviceList(t, base)
	return operate(t, base, fmt.Sprintf(`{"Action":"settings","ID":%q,"Generation":%d,%s}`, id, st.Generation, fields), code)
}

func TestUnifiedSettingsAndUsage(t *testing.T) {
	for _, nas := range []bool{true, false} {
		t.Run(fmt.Sprintf("NAS=%v", nas), func(t *testing.T) {
			s := portalNAS(t, t.TempDir())
			app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "HEAD" {
					w.WriteHeader(401)
					return
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				w.Write(raw)
			}))
			defer app.Close()
			port := app.Listener.Addr().(*net.TCPAddr).Port
			_, own := portalClient(t, s, "1001", t.TempDir())
			_, guest := portalClient(t, s, "1002", t.TempDir())
			if nas {
				changePort(t, s, "1001", fmt.Sprintf(`{"Action":"add","Port":%d}`, port), 200)
			} else {
				published := operate(t, own, fmt.Sprintf(`{"Action":"forward-add","Target":"%d"}`, port), 200)
				if len(published.Forwards) != 1 || published.Forwards[0].Info == nil || published.Forwards[0].Info.Usage == nil {
					t.Fatal("新发布的连接未立即返回详情")
				}
			}
			orig := serviceList(t, own).Forwards[0]
			shareAction(t, s, "1001", "share", orig.ID, "#1002", 200)
			alias := serviceList(t, guest).Forwards[0]
			ruleChange(t, guest, alias.ID, `"Name":"无权编辑"`, 400)
			ruleChange(t, guest, orig.ID, `"Rate":64`, 400)
			ruleChange(t, guest, alias.ID, `"Pin":true,"Rate":0`, 400)
			ruleChange(t, own, orig.ID, `"Rate":8`, 400)
			ruleChange(t, guest, alias.ID, `"Pin":true`, 200)
			st := ruleChange(t, own, orig.ID, `"Rate":64,"Name":"新名字"`, 200)
			v := st.Forwards[0]
			if v.ID != orig.ID || v.Name != "新名字" || v.Info == nil || v.Info.Pinned || v.Info.Limit != 64 || st.Outgoing[0].Name != v.Name {
				t.Fatalf("规则异常 %+v", v)
			}
			item := operate(t, guest, `{"Action":"forward-list","Inspect":true}`, 200).Forwards[0]
			if item.ID != alias.ID || item.Name != v.Name || !item.Info.Pinned || item.Info.Usage != nil || item.Info.Limit != 0 {
				t.Fatal("授权隔离或别名错误")
			}
			payload := bytes.Repeat([]byte("a"), 32768)
			started := time.Now()
			res, e := http.Post(guest+"/f/"+alias.ID, "application/octet-stream", bytes.NewReader(payload))
			must(t, e)
			got, e := io.ReadAll(res.Body)
			res.Body.Close()
			must(t, e)
			if !bytes.Equal(got, payload) || time.Since(started) < 400*time.Millisecond {
				t.Fatalf("限速或内容不符 %d", len(got))
			}
			info := serviceList(t, own).Forwards[0].Info
			if info.Reach != "HTTP 401" || info.Usage.Sent != 32768 || info.Usage.Received != 32768 || info.Usage.Last == 0 || info.Usage.Requests != 1 {
				t.Fatalf("探测、字节或计次异常 %+v %+v", info, info.Usage)
			}
			if strings.Contains(changePort(t, s, "1002", "", 200), `"Usage"`) {
				t.Fatal("分享泄露全局统计")
			}
			if nas {
				changePort(t, s, "1001", fmt.Sprintf(`{"Action":"toggle","ID":%q,"Enabled":false}`, orig.ID), 200)
			} else {
				paused := operate(t, own, fmt.Sprintf(`{"action":"forward-toggle","ID":%q,"Enabled":false}`, orig.ID), 200)
				if paused.Forwards[0].Name != "新名字" {
					t.Fatal("暂停后丢失新名称")
				}
			}
			off := serviceList(t, guest)
			if len(off.Forwards) != 0 || len(off.Inactive) != 1 || off.Inactive[0].Info.Usage != nil {
				t.Fatal("暂停连接应只显示状态")
			}
			shareAction(t, s, "1001", "revoke", alias.ID, "", 200)
			if len(serviceList(t, guest).Inactive) != 0 {
				t.Fatal("撤销后仍然显示占位信息")
			}
			if !nas {
				again := operate(t, own, fmt.Sprintf(`{"action":"forward-toggle","ID":%q,"Enabled":true}`, orig.ID), 200)
				if len(again.Forwards) != 1 || again.Forwards[0].Info == nil || again.Forwards[0].Info.Limit != 64 || again.Forwards[0].Name != "新名字" {
					t.Fatal("恢复后未立即返回既有限速和名称")
				}
			}
		})
	}
}

func TestUnifiedExpirationTCP(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	_, own := portalClient(t, s, "1001", t.TempDir())
	_, guest := portalClient(t, s, "1002", t.TempDir())
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	must(t, e)
	defer ln.Close()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	changePort(t, s, "1001", fmt.Sprintf(`{"Action":"add","TCP":true,"Port":%d}`, ln.Addr().(*net.TCPAddr).Port), 200)
	st := serviceList(t, own)
	id := st.Forwards[0].ID
	ruleChange(t, own, id, `"Rate":64`, 200)
	share := func(ttl int, code int) Status {
		return operate(t, own, fmt.Sprintf(`{"Action":"share","ID":%q,"Generation":%d,"Target":"#1002","TTL":%d}`, id, st.Generation, ttl), code)
	}
	share(-1, 400)
	if share(3, 200).Outgoing[0].Expires <= time.Now().Unix() {
		t.Fatal("有效期未设置")
	}
	remote := serviceList(t, guest)
	alias := remote.Forwards[0].ID
	port := operate(t, guest, fmt.Sprintf(`{"Action":"suggest-port","ID":%q,"Generation":%d}`, alias, remote.Generation), 200).Suggested
	if port == 0 {
		t.Fatal("端口建议为空")
	}
	operate(t, guest, fmt.Sprintf(`{"Action":"map-port","ID":%q,"Generation":%d,"Port":%d}`, alias, remote.Generation, port), 200)
	c, e := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	must(t, e)
	defer c.Close()
	c.SetDeadline(time.Now().Add(6 * time.Second))
	start := time.Now()
	data := bytes.Repeat([]byte{7}, 16384)
	_, e = c.Write(data)
	must(t, e)
	got := make([]byte, len(data))
	_, e = io.ReadFull(c, got)
	must(t, e)
	if !bytes.Equal(data, got) || time.Since(start) < 180*time.Millisecond {
		t.Fatal("TCP 限速或内容异常")
	}
	if u := serviceList(t, own).Forwards[0].Info.Usage; u.Sent != 16384 || u.Received != 16384 || u.Active != 1 {
		t.Fatalf("TCP 计量异常 %+v", u)
	}
	if _, e = c.Read(got); e == nil || strings.Contains(e.Error(), "timeout") {
		t.Fatal("过期未中断 TCP")
	}
	if len(serviceList(t, guest).Forwards) != 1 || serviceList(t, guest).Forwards[0].Bound {
		t.Fatal("过期未关闭本机端口")
	}
	share(0, 200)
	if serviceList(t, own).Outgoing[0].ID == alias {
		t.Fatal("重新分享沿用旧标识")
	}
}

// 两个身份同时下载同一个服务，只能获得一份额度。授权到期应在页面刷新之前关闭事件流。
func TestUnifiedQuotaAndExpiryHTTP(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	_, owner := portalClient(t, s, "1001", t.TempDir())
	_, guest := portalClient(t, s, "1002", t.TempDir())
	closed := make(chan struct{})
	payload := bytes.Repeat([]byte("q"), 32768)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/events" {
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
		w.Write(payload)
	}))
	defer app.Close()
	changePort(t, s, "1001", fmt.Sprintf(`{"Action":"add","Port":%d}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	origin := serviceList(t, owner).Forwards[0]
	st := ruleChange(t, owner, origin.ID, `"Rate":64`, 200)
	shareAction(t, s, "1001", "share", origin.ID, "#1002", 200)
	alias := serviceList(t, guest).Forwards[0]
	done := make(chan error, 2)
	client := http.Client{Timeout: 7 * time.Second}
	start := time.Now()
	for _, url := range []string{origin.URL, alias.URL} {
		go func() {
			res, e := client.Get(url + "/data")
			if e == nil {
				defer res.Body.Close()
				var data []byte
				data, e = io.ReadAll(res.Body)
				if !bytes.Equal(data, payload) {
					e = fmt.Errorf("内容长度异常 %d", len(data))
				}
			}
			done <- e
		}()
	}
	for range 2 {
		must(t, <-done)
	}
	elapsed := time.Since(start)
	if elapsed < 900*time.Millisecond || serviceList(t, owner).Forwards[0].Info.Usage.Sent != 65536 {
		t.Fatal("分享没有共用限速和计量")
	}
	t.Logf("64 KiB/s 额度，两账号合计 64 KiB 耗时 %s", elapsed)
	shareAction(t, s, "1001", "revoke", alias.ID, "", 200)
	operate(t, owner, fmt.Sprintf(`{"Action":"share","ID":%q,"Generation":%d,"Target":"#1002","TTL":3}`, origin.ID, st.Generation), 200)
	current := serviceList(t, guest).Forwards[0]
	resp, e := client.Get(current.URL + "/events")
	must(t, e)
	defer resp.Body.Close()
	buf := make([]byte, len("data: ok\n\n"))
	_, e = io.ReadFull(resp.Body, buf)
	must(t, e)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("授权到期未中断事件流")
	}
	r, e := client.Get(current.URL + "/data")
	must(t, e)
	r.Body.Close()
	if r.StatusCode != 503 {
		t.Fatal("授权到期后原地址仍可读")
	}
}
