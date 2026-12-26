package client

import (
	"context"
	"fmt"
	"fngitlink/internal/gateway"
	"fngitlink/internal/link"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// Exercise the actual inline scripts with mock controls, not a live browser or NAS.
func TestPageScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("optional script integration test requires Node.js 24+")
	}
	if exec.Command(node, "-e", "process.exit(Number(process.versions.node.split('.')[0]) < 24 ? 1 : 0)").Run() != nil {
		t.Skip("optional script integration test requires Node.js 24+")
	}
	root := gateway.New(t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Trim-Userid", "1000")
		root.ServeHTTP(w, r)
	}))
	defer server.Close()
	_, first := local(t)
	_, second := local(t)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "mock-http-service")
	}))
	defer service.Close()
	providerPort := service.Listener.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/pages.mjs", server.URL+link.Base+"/", first, second, strconv.Itoa(providerPort), strconv.Itoa(freePort(t)))
	result, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script integration failed %v %s", err, result)
	}
	t.Logf("%s", result)
}
