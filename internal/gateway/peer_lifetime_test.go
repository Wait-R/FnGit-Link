package gateway

import (
	"net"
	"os"
	"os/exec"
	"testing"
	"testing/synctest"
	"time"

	"fngitlink/internal/link"
)

// Exercise the real per-socket lifetime and keepalives using a virtual clock.
// The companion socket uses the same account, but has its own start time.
func TestUnifiedPeerLifetime(t *testing.T) {
	// yamux caches timers in a process-global sync.Pool. A timer created
	// by synctest cannot be reused outside its virtual clock (or vice versa).
	if os.Getenv("FNGATEWAY_CLOCK_TEST") != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestUnifiedPeerLifetime$", "-test.timeout=45s")
		cmd.Env = append(os.Environ(), "FNGATEWAY_CLOCK_TEST=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("独立时钟验证失败 %v\n%s", err, out)
		}
		return
	}
	g := NewUnified(t.TempDir(), "#1000")
	synctest.Test(t, func(t *testing.T) {
		start := func(transport string) *link.Socket {
			t.Helper()
			a, b := net.Pipe()
			server, err := link.ConnectStream(a, false)
			if err != nil {
				t.Fatal(err)
			}
			client, err := link.ConnectDesktop(b, 0)
			if err != nil {
				t.Fatal(err)
			}
			go g.servePeer("1000", server, transport)
			if err := client.Call(t.Context(), "/ready", ""); err != nil {
				t.Fatal(err)
			}
			return client
		}
		check := func(want int) {
			t.Helper()
			synctest.Wait()
			g.mu.Lock()
			defer g.mu.Unlock()
			if len(g.devices) != want {
				t.Fatalf("设备数 %d，预期 %d", len(g.devices), want)
			}
		}
		a := start("ws")
		defer a.Close()
		time.Sleep(6 * time.Hour)
		b := start("http")
		defer b.Close()
		time.Sleep(6*time.Hour - time.Second)
		check(2)
		if a.IsClosed() || b.IsClosed() {
			t.Fatal("同账号通道提前关闭")
		}
		time.Sleep(2 * time.Second)
		check(1)
		if !a.IsClosed() || b.Call(t.Context(), "/ready", "") != nil {
			t.Fatal("第一条通道到期影响了第二条")
		}
		fresh := start("ws")
		defer fresh.Close()
		check(2)
		time.Sleep(6 * time.Hour)
		check(1)
		if !b.IsClosed() || fresh.Call(t.Context(), "/ready", "") != nil {
			t.Fatal("新通道被原到期时间关闭")
		}
		fresh.Close()
		check(0)
	})
}
