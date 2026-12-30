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
				operate(t, own, fmt.Sprintf(`{"Action":"forward-add","Target":"%d"}`, port), 200)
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
