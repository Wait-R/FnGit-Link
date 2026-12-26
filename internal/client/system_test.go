package client

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"fngitlink/internal/gateway"
	"fngitlink/internal/link"
	"github.com/coder/websocket"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func nas(t *testing.T) *httptest.Server {
	g := gateway.New(t.TempDir())
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return srv
}
func freePort(t *testing.T) int {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	must(t, e)
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}
func local(t *testing.T) (*Client, string) {
	srv := httptest.NewUnstartedServer(nil)
	c := New(srv.Listener.Addr().String())
	srv.Config.Handler = c
	srv.Start()
	t.Cleanup(func() { c.Close(); srv.Close() })
	return c, srv.URL
}
func pair(t *testing.T, srv *httptest.Server, uid string) (*Client, string) {
	t.Helper()
	c, base := local(t)
	payload := fmt.Sprintf("{\"action\":\"connect\",\"url\":\"%s%s/\"}", srv.URL, link.Base)
	req, e := http.NewRequest("POST", base+"/api", strings.NewReader(payload))
	must(t, e)
	req.Header.Set("Origin", base)
	req.Header.Set("X-FnGit-UI", "1")
	res, e := http.DefaultClient.Do(req)
	must(t, e)
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	var result struct{ Redirect string }
	must(t, json.NewDecoder(res.Body).Decode(&result))
	parts := strings.Split(result.Redirect, ".")
	ticket := parts[len(parts)-1]
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	// Emulate two browser WebSockets. Only this loopback test harness supplies the fnOS identity.
	dial := func(address string, headers http.Header) *websocket.Conn {
		ws, r, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(address, "http"), &websocket.DialOptions{HTTPHeader: headers})
		if err != nil {
			if r != nil {
				t.Log(r.Status)
			}
			t.Fatal(err)
		}
		ws.SetReadLimit(4 << 20)
		t.Cleanup(func() { ws.CloseNow() })
		return ws
	}
	a := dial(srv.URL+link.Base+"/link", http.Header{"Origin": {srv.URL}, "X-Trim-Userid": {uid}})
	b := dial(base+"/pair", http.Header{"Origin": {srv.URL}})
	must(t, b.Write(ctx, websocket.MessageText, []byte(ticket)))
	relay := func(src, dst *websocket.Conn) {
		defer dst.CloseNow()
		for {
			kind, data, err := src.Read(ctx)
			if err != nil {
				return
			}
			if dst.Write(ctx, kind, data) != nil {
				return
			}
		}
	}
	go relay(a, b)
	go relay(b, a)
	for range 300 {
		if c.status().Online {
			return c, base
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("pair failed")
	return nil, ""
}
func TestService(t *testing.T) {
	srv := nas(t)
	provider, _ := pair(t, srv, "1000")
	caller, _ := pair(t, srv, "1000")
	stranger, _ := pair(t, srv, "1001")
	release := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(link.ShareHeader) != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Trim-Userid") != "" {
			t.Error("private headers forwarded")
		}
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, "model-a")
			return
		}
		data, _ := io.ReadAll(r.Body)
		if string(data) != "request-body" || r.Header.Get("Authorization") != "Bearer example" || r.URL.RequestURI() != "/v1/chat/completions?x=42" || r.Method != "POST" {
			t.Errorf("incorrect request %s %s", r.Method, r.URL.RequestURI())
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: hello\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-time.After(7 * time.Second):
			t.Error("stream was buffered")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	ctx := context.Background()
	p := model.Listener.Addr().(*net.TCPAddr).Port
	must(t, provider.start(ctx, "publish", p, ""))
	k := provider.status().Key
	if stranger.start(ctx, "use", freePort(t), k) == nil {
		t.Fatal("wrong user gained access")
	}
	if caller.start(ctx, "use", freePort(t), rand.Text()) == nil {
		t.Fatal("wrong key accepted")
	}
	cp := freePort(t)
	must(t, caller.start(ctx, "use", cp, k))
	url := "http://127.0.0.1:" + strconv.Itoa(cp)
	h := http.Client{Timeout: 10 * time.Second}
	req, _ := http.NewRequest("POST", url+"/v1/chat/completions?x=42", strings.NewReader("request-body"))
	req.Header.Set("Cookie", "private=1")
	req.Header.Set("Authorization", "Bearer example")
	res, err := h.Do(req)
	must(t, err)
	defer res.Body.Close()
	reader := bufio.NewReader(res.Body)
	line, e := reader.ReadString('\n')
	must(t, e)
	close(release)
	if line != "data: hello\n" {
		t.Fatalf("bad stream %q, status %s", line, res.Status)
	}
	rest, e := io.ReadAll(reader)
	must(t, e)
	if string(rest) != "\ndata: [DONE]\n\n" {
		t.Fatalf("bad end %q", rest)
	}
	get := func(origin string, status int) {
		req, _ := http.NewRequest("GET", url+"/v1/models", nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, e := h.Do(req)
		must(t, e)
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != status || (status == 200 && string(body) != "model-a") {
			t.Fatalf("got %s %s", res.Status, string(body))
		}
	}
	get("", 200)
	get("https://not-allowed.example", 403)
	provider.stop()
	get("", 503)
	caller.stop()
	if _, e = h.Get(url); e == nil {
		t.Fatal("listener stayed up after stop")
	}
}
func TestBoundaries(t *testing.T) {
	srv := nas(t)
	_, helper := local(t)
	for path, want := range map[string]int{srv.URL + link.Base + "/meta": 401, srv.URL + link.Base + link.Repo + "/info/refs": 401, helper + "/api": 403} {
		resp, err := http.Get(path)
		must(t, err)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s returned %s", path, resp.Status)
		}
	}
	for _, s := range []string{"https://fnos.net/example", "http://example.com", "http://example.com:1234", "https://u:p@example.com", "https://bad$host", "https://example.com/?secret=123"} {
		if _, err := originOf(s); err == nil {
			t.Error("accepted bad URL")
		}
	}
}

func TestAPIRequestMetadata(t *testing.T) {
	for _, test := range []struct {
		name    string
		headers http.Header
		want    bool
	}{
		{"curl", http.Header{}, true},
		{"node fetch", http.Header{"Sec-Fetch-Mode": {"cors"}}, true},
		{"cross-origin", http.Header{"Sec-Fetch-Mode": {"cors"}, "Origin": {"https://example.invalid"}}, false},
		{"opaque origin", http.Header{"Origin": {"null"}}, false},
		{"prefetch", http.Header{"Sec-Fetch-Site": {"cross-site"}}, false},
		{"document", http.Header{"Sec-Fetch-Mode": {"navigate"}}, false},
		{"image", http.Header{"Sec-Fetch-Dest": {"image"}}, false},
		{"preflight", http.Header{"Access-Control-Request-Method": {"POST"}}, false},
		{"referrer", http.Header{"Referer": {"https://example.invalid"}}, false},
		{"multiple modes", http.Header{"Sec-Fetch-Mode": {"cors", "no-cors"}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if localAPIRequest(&http.Request{Header: test.headers}) != test.want {
				t.Fatal("unexpected result")
			}
		})
	}
}
func TestGit(t *testing.T) {
	srv := nas(t)
	_, a := pair(t, srv, "1000")
	_, b := pair(t, srv, "1000")
	dir := t.TempDir()
	run := func(where string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir = where
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_AUTHOR_NAME=Probe", "GIT_COMMITTER_NAME=Probe", "GIT_AUTHOR_EMAIL=probe@example.invalid", "GIT_COMMITTER_EMAIL=probe@example.invalid")
		result, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, result, err)
		}
		return strings.TrimSpace(string(result))
	}
	remote := "https://fnlink.example.invalid" + link.Base + link.Repo
	clone := func(base, dest string) string {
		run(dir, "clone", "-c", "url."+base+link.Repo+".insteadOf="+remote, remote, dest)
		path := filepath.Join(dir, dest)
		if run(path, "config", "--get", "remote.origin.url") != remote {
			t.Fatal("unstable remote")
		}
		return path
	}
	one := clone(a, "a")
	run(one, "checkout", "-B", "main")
	must(t, os.WriteFile(filepath.Join(one, "demo.txt"), []byte("first"), 0600))
	run(one, "add", ".")
	run(one, "commit", "-m", "initial")
	run(one, "push", "-u", "origin", "main")
	two := clone(b, "b")
	must(t, os.WriteFile(filepath.Join(two, "demo.txt"), []byte("second"), 0600))
	run(two, "add", ".")
	run(two, "commit", "-m", "second")
	run(two, "push")
	run(one, "pull", "--ff-only")
	if run(one, "rev-parse", "HEAD") != run(two, "rev-parse", "HEAD") {
		t.Fatal("different heads")
	}
	_, other := pair(t, srv, "1001")
	if out := run(dir, "ls-remote", other+link.Repo); out != "" {
		t.Fatalf("different UID sees refs: %s", out)
	}
	if os.Getenv("FNGIT_LARGE") == "1" {
		data := make([]byte, 7<<20)
		for i := range 15 {
			rand.Read(data)
			must(t, os.WriteFile(filepath.Join(one, fmt.Sprintf("%02d.bin", i)), data, 0600))
		}
		run(one, "add", ".")
		run(one, "commit", "-m", "105 MiB random payload")
		t.Log("starting 105 MiB push")
		run(one, "push")
		t.Log("push done; re-cloning")
		three := clone(b, "large")
		got, e := os.ReadFile(filepath.Join(three, "14.bin"))
		must(t, e)
		if !bytes.Equal(got, data) || run(three, "rev-parse", "HEAD") != run(one, "rev-parse", "HEAD") {
			t.Fatal("large file mismatch")
		}
		run(three, "fsck", "--full")
	}
}
