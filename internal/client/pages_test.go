package client

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"fngitlink/internal/gateway"
	"fngitlink/internal/link"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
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
	t.Run("sync-status", func(t *testing.T) {
		if out, e := exec.CommandContext(t.Context(), node, "testdata/sync_status.mjs").CombinedOutput(); e != nil {
			t.Fatalf("同步状态刷新测试失败 %v %s", e, out)
		}
	})
	t.Run("reconnect", func(t *testing.T) {
		if out, e := exec.CommandContext(t.Context(), node, "testdata/reconnect.mjs").CombinedOutput(); e != nil {
			t.Fatalf("长断网脚本测试失败 %v %s", e, out)
		}
	})
	for _, mode := range []string{"direct", "rewritten", "poll"} {
		t.Run(mode, func(t *testing.T) { testPages(t, node, mode) })
	}
}

func testPages(t *testing.T, node, mode string) {
	root := gateway.New(t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Trim-Userid", "1000")
		if mode != "direct" {
			r.Host = "proxy.internal"
		}
		if mode == "poll" && r.URL.Path == link.Base+"/link" {
			http.Error(w, "WebSocket unavailable", 502)
			return
		}
		root.ServeHTTP(w, r)
	}))
	defer server.Close()
	client, first := local(t)
	_, second := local(t)
	ack := make(chan struct{}, 1)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: ready\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-ack:
				fmt.Fprint(w, "data: [DONE]\n\n")
			case <-time.After(6 * time.Second):
				t.Error("browser transport buffered SSE")
			}
			return
		}
		if r.URL.Path == "/ack" {
			ack <- struct{}{}
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/echo" {
			w.Header().Set("Content-Type", "application/octet-stream")
			fmt.Fprint(w, strings.Repeat("z", 2<<20))
			return
		}
		if r.URL.Path == "/duplex" {
			ctrl := http.NewResponseController(w)
			if err := ctrl.EnableFullDuplex(); err != nil {
				t.Error(err)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			if _, err := io.Copy(w, r.Body); err != nil {
				t.Error(err)
			}
			return
		}
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "mock-http-service")
	}))
	defer service.Close()
	providerPort := service.Listener.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/pages.mjs", server.URL+link.Base+"/", first, second, strconv.Itoa(providerPort), strconv.Itoa(freePort(t)), mode)
	var log bytes.Buffer
	cmd.Stderr = &log
	out, err := cmd.StdoutPipe()
	must(t, err)
	in, err := cmd.StdinPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()
	lines := bufio.NewScanner(out)
	ready := false
	for lines.Scan() {
		if lines.Text() == "READY" {
			ready = true
			report := client.diagnose(ctx, "")
			expected := "WebSocket"
			if mode == "poll" {
				expected = "HTTP 备用通道"
			}
			if !strings.Contains(report, expected) || strings.Contains(report, server.URL) {
				t.Fatalf("通道诊断不符 %s", report)
			}
			if mode == "poll" {
				verifyGit(t, first, second, "")
			}
			must(t, in.Close())
		} else {
			t.Log(lines.Text())
		}
	}
	must(t, lines.Err())
	if err := cmd.Wait(); err != nil || !ready {
		t.Fatalf("script integration failed %v %s", err, log.String())
	}
}
