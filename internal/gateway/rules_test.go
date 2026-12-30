package gateway

import (
	"context"
	"fngitlink/internal/link"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUnifiedRuleRestart(t *testing.T) {
	root := t.TempDir()
	g := NewUnified(root, "#1000")
	for _, uid := range []string{"1000", "1002"} {
		if !g.identity(&http.Request{}, uid) {
			t.Fatal("测试身份未登记")
		}
	}
	if code, _ := g.updatePort("1000", portInput{Action: "add", Port: 8080}); code != 0 {
		t.Fatal(code)
	}
	id := g.ports["1000"][0].ID
	n := 32
	pin := true
	if code, _ := g.changeShare("1000", shareInput{Action: "settings", ID: id, Name: "新名称", Limit: &n, Pin: &pin}); code != 0 {
		t.Fatal(code)
	}
	if code, _ := g.changeShare("1000", shareInput{Action: "share", ID: id, Recipient: "#1002", TTL: 3600}); code != 0 {
		t.Fatal(code)
	}
	m := g.meter("1000", id)
	w, _, done := m.traffic.Track(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), nil, false)
	w.Write([]byte("sample"))
	done()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g.UsageLoop(ctx)
	original := g.sharedView("1002").Received[0]
	g = NewUnified(root, "#1000")
	if g.prepareShares("1002") != nil {
		t.Fatal("分享未恢复")
	}
	name := ""
	info := g.ownerInfo("1000", id, &name, true)
	if !info.Pinned || info.Limit != 32 || name != "新名称" || info.Usage.Sent != 6 || info.Usage.Active != 0 || info.Usage.SendSpeed != 0 {
		t.Fatalf("设置或当日数据未恢复 %+v", info)
	}
	after := g.sharedView("1002").Received[0]
	if original.ID != after.ID || after.Name != name || original.Info.Expires != after.Info.Expires || after.Info.Pinned || after.Info.Usage != nil {
		t.Fatal("授权重载异常")
	}
	// 已经到期的授权在重启后不能恢复。
	grant := g.access.Grants[original.ID]
	grant.Expires = time.Now().Unix() - 1
	g.access.Grants[original.ID] = grant
	if saveJSON(root, accessName, g.access.accessFile) != nil {
		t.Fatal("写入测试数据失败")
	}
	g = NewUnified(root, "#1000")
	if _, _, ok := g.sharedRoute("1002", original.ID); ok || len(g.access.Grants) != 0 {
		t.Fatal("过期分享复活")
	}
}

func TestUnifiedIndependentTraffic(t *testing.T) {
	var a, b link.Traffic
	a.Limit(32)
	transfer := func(m *link.Traffic) error {
		w, _, done := m.Track(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), nil, false)
		defer done()
		_, err := w.Write(make([]byte, 16384))
		return err
	}
	start := time.Now()
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- transfer(&a) }()
	}
	if transfer(&b) != nil || time.Since(start) > 400*time.Millisecond {
		t.Fatal("独立规则受到另一条限速影响")
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if time.Since(start) < 900*time.Millisecond || a.Snapshot().Sent != 32768 || b.Snapshot().Sent != 16384 {
		t.Fatal("多路访问未共享额度或计数不符")
	}
}
