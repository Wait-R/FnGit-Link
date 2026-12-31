package client

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitGateway(t *testing.T, base string, ok func(Status) bool) Status {
	t.Helper()
	for range 400 {
		st := operate(t, base, `{"action":"status"}`, 200)
		if ok(st) {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("未进入预期的恢复状态")
	return Status{}
}

func pairingTicket(c *Client) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ticket
}

func interruptPeer(t *testing.T, c *Client, base string) {
	t.Helper()
	c.mu.RLock()
	s := c.peer
	c.mu.RUnlock()
	if s == nil {
		t.Fatal("通道未建立")
	}
	s.Close()
	waitGateway(t, base, func(st Status) bool {
		c.mu.RLock()
		defer c.mu.RUnlock()
		return !st.Online && c.peer == nil
	})
}

func TestUnifiedAccountContinuity(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	provider, a := portalClient(t, s, "1000", t.TempDir())
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ready")
	}))
	defer app.Close()
	first := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":"%d"}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	consumer, b := portalClient(t, s, "1000", t.TempDir())
	snapshot := serviceList(t, b)
	if snapshot.Profile == "" || snapshot.Profile != first.Profile || len(snapshot.Forwards) != 1 || len(snapshot.Devices) != 2 {
		t.Fatal("同账号没有各自独立的连接")
	}
	url := snapshot.Forwards[0].URL
	check := func() {
		t.Helper()
		res, err := http.Get(url + "/v1/models")
		must(t, err)
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		must(t, err)
		if res.StatusCode != 200 || string(b) != "ready" {
			t.Fatal("原地址未恢复")
		}
	}
	check()
	ticket := pairingTicket(consumer)
	for i := range 3 {
		interruptPeer(t, consumer, b)
		if st := serviceList(t, a); st.Generation != first.Generation || !st.Forwards[0].Online {
			t.Fatal("访问端重连影响了提供端")
		}
		testBridge(t, consumer, b, s.URL, "1000", ticket, nil)
		waitGateway(t, b, func(st Status) bool { return st.Ready && st.Generation == snapshot.Generation+uint64(i+1) })
		check()
	}
	release := fmt.Sprintf(`{"action":"retire-pairing","url":%q,"generation":%d}`, s.URL, first.Generation)
	operate(t, a, release, 400)
	check()
	interruptPeer(t, provider, a)
	testBridge(t, provider, a, s.URL, "1000", pairingTicket(provider), nil)
	waitGateway(t, a, func(st Status) bool { return st.Ready && st.Generation > first.Generation })
	for range 100 {
		st := serviceList(t, a)
		if st.Forwards[0].Online {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	check()
	interruptPeer(t, provider, a)
	operate(t, a, release, 400) // stale recovery cannot retire a newer page
	testBridge(t, provider, a, s.URL, "1001", pairingTicket(provider), nil)
	st := waitGateway(t, a, func(st Status) bool { return st.IdentityChanged })
	if st.Online || st.Ready || len(st.Forwards) != 0 || pairingTicket(provider) != "" || st.Warning == "" {
		t.Fatal("异账号配对没有彻底停止")
	}
	_, other := portalClient(t, s, "1001", t.TempDir())
	if len(serviceList(t, other).Forwards) != 0 {
		t.Fatal("本机端口泄露到其他账号")
	}
	if operate(t, a, `{"action":"disconnect"}`, 200).IdentityChanged {
		t.Fatal("无法重置账号确认提示")
	}
}

func TestUnifiedPersistentIdentity(t *testing.T) {
	root := t.TempDir()
	s := portalNAS(t, root)
	c, base := localAt(t, "127.0.0.1:0", t.TempDir())
	c.unified = true
	c.EnableDesktop()
	connect := func(uid, profile string, code int) {
		operate(t, base, fmt.Sprintf(`{"action":"connect","url":%q,"accountID":%q,"profile":%q}`, s.URL, uid, profile), code)
	}
	connect("1000", "", 400)
	connect("", "invalid", 400)
	connect("", "", 200)
	// An unreadable directory must not expose an unverified socket. The
	// same page can retry without losing the original pairing ticket.
	file := filepath.Join(root, "1000", ".forward-id")
	must(t, os.MkdirAll(file, 0700))
	ticket := pairingTicket(c)
	testBridge(t, c, base, s.URL, "1000", ticket, nil)
	failed := waitGateway(t, base, func(st Status) bool { return st.Warning != "" })
	if failed.Online || failed.IdentityChanged || ticket != pairingTicket(c) {
		t.Fatal("目录暂不可读不应清除配对或标记账号变化")
	}
	must(t, os.Remove(file))
	testBridge(t, c, base, s.URL, "1000", ticket, nil)
	ready := waitGateway(t, base, func(st Status) bool { return st.Ready })
	if !validKey.MatchString(ready.Profile) || ready.Warning != "" {
		t.Fatal("目录恢复后未绑定身份")
	}
	interruptPeer(t, c, base)
	operate(t, base, fmt.Sprintf(`{"action":"retire-pairing","url":%q,"generation":%d}`, s.URL, ready.Generation), 200)
	if pairingTicket(c) != "" {
		t.Fatal("旧配对页仍有效")
	}
	connect("1000", ready.Profile, 200)
	testBridge(t, c, base, s.URL, "1000", pairingTicket(c), nil)
	waitGateway(t, base, func(st Status) bool { return st.Ready })
	for _, pair := range [][2]string{{"1001", ready.Profile}, {"1000", strings.Repeat("A", 26)}} {
		operate(t, base, `{"action":"disconnect"}`, 200)
		connect(pair[0], pair[1], 200)
		testBridge(t, c, base, s.URL, "1000", pairingTicket(c), nil)
		if st := waitGateway(t, base, func(st Status) bool { return st.IdentityChanged }); st.Online || st.Ready {
			t.Fatal("错误启用其他设备或用户的配置")
		}
	}
}
