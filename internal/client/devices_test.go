package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGatewayDevices(t *testing.T) {
	srv := nas(t)
	desktop := func(uid, storage string) (*Client, string) {
		client, base := localAt(t, "127.0.0.1:0", storage)
		client.EnableDesktop()
		connectTestPeer(t, client, base, srv.URL, uid, nil)
		return client, base
	}
	dir := t.TempDir()
	_, a := desktop("1000", dir)
	client, b := desktop("1000", t.TempDir())
	_, other := desktop("1001", dir)
	const list = `{"action":"forward-list"}`
	const name = `{"action":"device-name","Name":"渲染工作站","Generation":1}`
	operate(t, a, name, 200)
	operate(t, a, `{"action":"device-name","Name":"bad\nlabel","Generation":1}`, 400)
	operate(t, a, `{"action":"device-name","Name":"old","Generation":2}`, 400)
	var calls atomic.Int32
	var code atomic.Int32
	code.Store(204)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "HEAD" || r.URL.Path != "/" {
			t.Error("监测路径异常")
		}
		calls.Add(1)
		w.WriteHeader(int(code.Load()))
	}))
	defer model.Close()
	created := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":%q}`, model.URL), 200)
	if len(created.Devices) != 2 || created.Devices[0].Services != 1 {
		t.Fatal("发布后本机计数仍是注册前的快照")
	}
	entry := created.Forwards[0]
	st := operate(t, b, list, 200)
	if len(st.Devices) != 2 || !st.Devices[0].Local || st.Devices[1].Name != "渲染工作站" || st.Devices[1].Services != 1 || st.Forwards[0].Device != "渲染工作站" || st.Forwards[0].Target != "" || calls.Load() != 0 {
		t.Fatal("设备归属或默认监测异常")
	}
	isolated := operate(t, other, list, 200)
	if len(isolated.Devices) != 1 || len(isolated.Forwards) != 0 || isolated.DeviceName != "" {
		t.Fatal("跨账号可见")
	}
	watch := fmt.Sprintf(`{"action":"forward-watch","ID":%q,"Generation":1,"Enabled":true}`, entry.ID)
	operate(t, other, watch, 400)
	operate(t, b, watch, 200)
	client.workers.Wait()
	check := func(want int32, count int32) {
		t.Helper()
		row := operate(t, b, list, 200).Forwards[0]
		if !row.Watching || !strings.Contains(row.Health, fmt.Sprintf("HTTP %d", want)) || calls.Load() != count {
			t.Fatalf("状态与请求次数异常 %s %d", row.Health, calls.Load())
		}
	}
	check(204, 1)
	check(204, 1)
	for i, v := range []int32{503, 204} {
		client.actions.Lock()
		client.fwd.checks[entry.ID].at = time.Now().Add(-time.Minute)
		client.actions.Unlock()
		code.Store(v)
		operate(t, b, list, 200)
		client.workers.Wait()
		check(v, int32(i+2))
	}
	operate(t, b, `{"action":"watch-clear","Generation":1}`, 200)
	if row := operate(t, b, list, 200).Forwards[0]; row.Watching || row.Health != "" {
		t.Fatal("停止后残留检测")
	}
	operate(t, a, `{"action":"disconnect"}`, 200)
	for i := 0; i < 80; i++ {
		if len(operate(t, b, list, 200).Devices) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(operate(t, b, list, 200).Devices) != 1 {
		t.Fatal("设备离线未移除")
	}
	_, again := desktop("1000", dir)
	if st := operate(t, again, list, 200); st.DeviceName != "渲染工作站" || st.Forwards[0].ID != entry.ID {
		t.Fatal("别名或固定链接丢失")
	}
}

func TestMonitorRepublish(t *testing.T) {
	srv := nas(t)
	dir := t.TempDir()
	c, a := localAt(t, "127.0.0.1:0", dir)
	c.EnableDesktop()
	connectTestPeer(t, c, a, srv.URL, "1000", nil)
	var code atomic.Int32
	code.Store(204)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(int(code.Load())) }))
	defer mock.Close()
	id := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":%q}`, mock.URL), 200).Forwards[0].ID
	operate(t, a, fmt.Sprintf(`{"action":"forward-watch","ID":%q,"Generation":1,"Enabled":true}`, id), 200)
	c.workers.Wait()
	toggle := func(on bool) Status {
		return operate(t, a, fmt.Sprintf(`{"action":"forward-toggle","ID":%q,"Enabled":%t}`, id, on), 200)
	}
	if st := toggle(false); st.Devices[0].Services != 0 || st.Forwards[0].Health != "" {
		t.Fatal("暂停时状态异常")
	}
	code.Store(503)
	if st := toggle(true); st.Devices[0].Services != 1 || st.Forwards[0].Health != "" {
		t.Fatal("重新发布仍显示旧的成功结果")
	}
	operate(t, a, `{"action":"forward-list"}`, 200)
	c.workers.Wait()
	if st := operate(t, a, `{"action":"status"}`, 200); !strings.Contains(st.Forwards[0].Health, "HTTP 503") {
		t.Fatal("没有复查")
	}
	operate(t, a, fmt.Sprintf(`{"action":"forward-delete","ID":%q}`, id), 200)
	if len(c.fwd.prefs.Watch) != 0 || len(c.fwd.checks) != 0 {
		t.Fatal("删除后仍占用监测名额")
	}
}

func TestMonitorAccountChange(t *testing.T) {
	srv := nas(t)
	_, a := pair(t, srv, "1000")
	c, b := localAt(t, "127.0.0.1:0", t.TempDir())
	c.EnableDesktop()
	connectTestPeer(t, c, b, srv.URL, "1000", nil)
	started := make(chan struct{})
	wait := make(chan struct{})
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-wait:
		case <-r.Context().Done():
		}
	}))
	defer mock.Close()
	defer close(wait)
	id := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":%q}`, mock.URL), 200).Forwards[0].ID
	operate(t, b, `{"action":"forward-list"}`, 200)
	operate(t, b, fmt.Sprintf(`{"action":"forward-watch","ID":%q,"Generation":1,"Enabled":true}`, id), 200)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("未启动检测")
	}
	operate(t, b, `{"action":"disconnect"}`, 200)
	connectTestPeer(t, c, b, srv.URL, "1001", nil)
	c.workers.Wait()
	st := operate(t, b, `{"action":"forward-list"}`, 200)
	if len(st.Forwards) > 0 || len(st.Devices) != 1 || len(c.fwd.checks) != 0 {
		t.Fatal("旧检测影响新账号")
	}
}
