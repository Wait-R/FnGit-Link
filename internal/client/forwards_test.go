package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func operate(t *testing.T, base, input string, code int) Status {
	t.Helper()
	req, err := http.NewRequest("POST", base+"/api", strings.NewReader(input))
	must(t, err)
	req.Header.Set("Origin", base)
	req.Header.Set("X-FnGit-UI", "1")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	must(t, err)
	if res.StatusCode != code {
		t.Fatalf("%s returned %d %s", input, res.StatusCode, b)
	}
	var st Status
	if code == 200 {
		must(t, json.Unmarshal(b, &st))
	}
	return st
}

func TestFixedForwards(t *testing.T) {
	srv := nas(t)
	dir := t.TempDir()
	provider, a := pairWithStorage(t, srv, "1000", dir)
	_, b := pair(t, srv, "1000")
	_, other := pairWithStorage(t, srv, "1001", dir)
	release := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Trim-Something") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Fngit-Share") != "" {
			t.Error("private headers leaked")
		}
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, "model-a")
			return
		}
		if r.Method != "POST" || r.URL.RequestURI() != "/v1/chat/completions?stream=true" || r.Header.Get("Authorization") != "Bearer demo" {
			t.Error("request changed")
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "message" {
			t.Error("body")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: hello\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-time.After(6 * time.Second):
			t.Error("stream was buffered")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "second") }))
	defer second.Close()
	add := func(addr string, code int) Status {
		return operate(t, a, fmt.Sprintf("{\"action\":\"forward-add\",\"name\":\"测试模型\",\"target\":%q}", addr), code)
	}
	st := add(strings.ReplaceAll(strings.TrimPrefix(model.URL, "http://"), ":", "："), 200)
	if !st.Ready || len(st.Forwards) != 1 || !st.Forwards[0].Online || !st.Forwards[0].Local {
		t.Fatalf("unexpected %+v", st)
	}
	id := st.Forwards[0].ID
	add(model.URL, 400)
	add(second.URL, 200)
	list := "{\"action\":\"forward-list\"}"
	foreign := operate(t, other, list, 200)
	if len(foreign.Forwards) != 0 {
		t.Fatal("cross-account listing")
	}
	remote := operate(t, b, list, 200)
	if len(remote.Forwards) != 2 || remote.Forwards[0].Local || remote.Forwards[0].Target != "" {
		t.Fatal("remote listing")
	}
	get := func(base, id, body string, code int) {
		t.Helper()
		res, e := http.Get(base + "/f/" + id + "/v1/models")
		must(t, e)
		defer res.Body.Close()
		out, e := io.ReadAll(res.Body)
		must(t, e)
		if res.StatusCode != code || !strings.Contains(string(out), body) {
			t.Fatalf("expected %d %s got %d %s", code, body, res.StatusCode, out)
		}
	}
	get(b, id, "model-a", 200)
	get(a, id, "model-a", 200)
	get(other, id, "", 503)
	badReq, _ := http.NewRequest("GET", b+"/f/"+id+"/v1/models", nil)
	badReq.Header.Set("Origin", "https://example.invalid")
	denied, e := http.DefaultClient.Do(badReq)
	must(t, e)
	denied.Body.Close()
	if denied.StatusCode != 403 {
		t.Fatal("browser origin allowed")
	}
	req, _ := http.NewRequest("POST", b+"/f/"+id+"/v1/chat/completions?stream=true", strings.NewReader("message"))
	req.Header.Set("Authorization", "Bearer demo")
	req.Header.Set("X-Trim-Something", "private")
	req.Header.Set("Cookie", "private=1")
	res, e := http.DefaultClient.Do(req)
	must(t, e)
	first, e := bufio.NewReader(res.Body).ReadString('\n')
	must(t, e)
	close(release)
	res.Body.Close()
	if first != "data: hello\n" {
		t.Fatalf("SSE: %q", first)
	}
	change := func(base, op string, on bool, code int) Status {
		return operate(t, base, fmt.Sprintf("{\"action\":\"forward-%s\",\"id\":%q,\"enabled\":%t}", op, id, on), code)
	}
	change(b, "delete", false, 400)
	stopped := change(a, "toggle", false, 200)
	get(b, id, "", 503)
	get(b, stopped.Forwards[1].ID, "second", 200)
	file := provider.configFile()
	data, e := os.ReadFile(file)
	must(t, e)
	if strings.Contains(string(data), "Bearer") || strings.Contains(string(data), "http://") {
		t.Fatal("unsafe storage")
	}
	provider.Close()
	again, a2 := pairWithStorage(t, srv, "1000", dir)
	st = operate(t, a2, list, 200)
	if len(st.Forwards) != 2 || st.Forwards[0].Enabled || st.Forwards[0].ID != id || !st.Forwards[1].Online {
		t.Fatalf("restore %+v", st)
	}
	change(a2, "toggle", true, 200)
	get(b, id, "model-a", 200)
	again.Close()
	_, a3 := pairWithStorage(t, srv, "1000", dir)
	st = operate(t, a3, list, 200)
	if len(st.Forwards) != 2 || st.Forwards[0].ID != id {
		t.Fatal("identity changed")
	}
	get(b, id, "model-a", 200)
	change(a3, "delete", false, 200)
	get(b, id, "", 503)
	_, another := pairWithStorage(t, nas(t), "1000", dir)
	if len(operate(t, another, list, 200).Forwards) != 0 {
		t.Fatal("cross-device restore")
	}
}
func TestTargets(t *testing.T) {
	c := New("127.0.0.1:19540")
	for _, v := range []string{"1234", "localhost:1234", "127.0.0.1：1234", "http://127.0.0.1:1234/", "http://127.0.0.1:1234/v1", "localhost:1234/v1/"} {
		if addr, err := c.target(v); err != nil || addr != "127.0.0.1:1234" {
			t.Errorf("bad valid %q", v)
		}
	}
	for _, v := range []string{"0", "65536", "19540", "192.168.2.1:22", "http://user:x@localhost:80", "127.0.0.1:8000/x", "http://other.test:80", "https://127.0.0.1:443", "localhost:80?q=x", "127.0.0.1:19540"} {
		if _, err := c.target(v); err == nil {
			t.Errorf("bad accepted %q", v)
		}
	}
}

func TestLinuxOfferRequiresConfirmation(t *testing.T) {
	c, base := local(t)
	const host = "https://nas.example.invalid"
	dial := func(origin string) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ws, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/device", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
		if res != nil && res.Body != nil {
			defer res.Body.Close()
		}
		if err != nil {
			return false
		}
		ws.CloseNow()
		return true
	}
	if dial(host) {
		t.Fatal("armed by default")
	}
	operate(t, base, "{\"action\":\"wait-device\"}", 200)
	if dial("http://127.0.0.1:4444") || !dial(host) {
		t.Fatal("invalid origin check")
	}
	for range 100 {
		if c.status().Offer != "" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	st := c.status()
	if st.Origin != "" || st.Online || st.Offer != host || dial("https://else.invalid") {
		t.Fatalf("offer must be pending only: %+v", st)
	}
	operate(t, base, "{\"action\":\"disconnect\"}", 200)
	if c.status().Offer != "" || dial(host) {
		t.Fatal("still armed")
	}
}
