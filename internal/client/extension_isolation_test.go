package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestUnifiedExtensionIsolation(t *testing.T) {
	nas := portalNAS(t, t.TempDir())
	home := t.TempDir()
	c, b := portalClient(t, nas, "1000", home)
	for _, port := range []string{"50501", "50502", "50503"} {
		operate(t, b, fmt.Sprintf(`{"action":"forward-add","target":%q,"TCP":%t}`, port, port == "50503"), 200)
	}
	st := serviceList(t, b)
	row := st.Forwards[0]
	set := func(key, id string, g uint64, want int) Status {
		return operate(t, b, fmt.Sprintf(`{"action":"extension","id":%q,"target":%q,"generation":%d}`, key, id, g), want)
	}
	for _, id := range []string{"*", "https://example.org", testOrigin, testExtension + "/", "null", strings.Repeat("z", 32)} {
		set(row.ID, id, st.Generation, 400)
	}
	set(st.Forwards[2].ID, testExtension, st.Generation, 400)
	set(row.ID, testExtension, st.Generation+1, 400)
	set(strings.Repeat("Z", 26), testExtension, st.Generation, 400)
	saved := set(row.ID, testExtension, st.Generation, 200)
	if saved.ExtensionCount != 1 || saved.Forwards[0].ExtensionID != testExtension {
		t.Fatal("未设置单服务扩展授权")
	}
	file := c.extensionFile()
	path := "/v1/models"
	pre := http.Header{"Access-Control-Request-Method": {"GET"}, "Access-Control-Request-Private-Network": {"true"}}
	probe := func(website, origin string, want int) {
		t.Helper()
		resp := extensionFetch(t, b, website, "OPTIONS", path, origin, pre, want)
		if want == 204 && resp.Header.Get("Access-Control-Allow-Private-Network") != "true" {
			t.Fatal("本地网络预检缺少精确许可")
		}
		resp.Body.Close()
	}
	probe(row.WebURL, testOrigin, 204)
	probe(st.Forwards[1].WebURL, testOrigin, 403)
	for _, origin := range []string{"null", "https://example.org", testOrigin + "/", testOrigin + ".example.org", extensionScheme + strings.Repeat("b", 32)} {
		probe(row.WebURL, origin, 403)
	}
	for _, bad := range []string{"/", "/api", "/api/v1/chat/completions", "/v1/responses", "/v1/models?x=1", "/v1/%6dodels", "/v1/models/", "//v1/models", "/v1/../v1/models"} {
		extensionFetch(t, b, row.WebURL, "GET", bad, testOrigin, nil, 403)
	}
	for _, h := range []http.Header{
		{"Origin": {testOrigin, testOrigin}}, {"Sec-Fetch-Mode": {"navigate"}}, {"Sec-Fetch-Dest": {"iframe"}}, {"Service-Worker": {"script"}}, {"Upgrade": {"websocket"}}, {"X-HTTP-Method-Override": {"DELETE"}}, {"Access-Control-Request-Method": {"GET"}},
	} {
		extensionFetch(t, b, row.WebURL, "GET", path, testOrigin, h, 403)
	}
	for _, h := range []http.Header{
		{"Access-Control-Request-Method": {"DELETE"}}, {"Access-Control-Request-Method": {"POST"}}, {"Access-Control-Request-Method": {"GET", "GET"}}, {"Access-Control-Request-Method": {"GET"}, "Access-Control-Request-Headers": {"Authorization, X-FnGit-UI"}}, {"Access-Control-Request-Method": {"GET"}, "Access-Control-Request-Headers": {"*"}},
	} {
		extensionFetch(t, b, row.WebURL, "OPTIONS", path, testOrigin, h, 403)
	}
	extensionFetch(t, b, row.WebURL, "POST", "/v1/chat/completions", testOrigin, http.Header{"Content-Type": {"text/plain"}}, 403)
	extensionFetch(t, b, b, "GET", "/f/"+row.ID+path, testOrigin, nil, 403)
	extensionFetch(t, b, b, "POST", "/api", testOrigin, nil, 403)
	operate(t, b, `{"action":"disconnect"}`, 200)
	probe(row.WebURL, testOrigin, 403)
	connectTestPeer(t, c, b, nas.URL, "1001", nil)
	probe(row.WebURL, testOrigin, 403)
	connectTestPeer(t, c, b, nas.URL, "1000", nil)
	probe(row.WebURL, testOrigin, 204)
	fresh := serviceList(t, b)
	set(row.ID, strings.Repeat("a", 32), fresh.Generation, 200)
	probe(row.WebURL, testOrigin, 403)
	probe(row.WebURL, extensionScheme+strings.Repeat("a", 32), 204)
	set(row.ID, "", st.Generation, 400)
	operate(t, b, `{"action":"disconnect"}`, 200)
	must(t, os.WriteFile(file, []byte(`{"bad":"*"}`), 0600))
	connectTestPeer(t, c, b, nas.URL, "1000", nil)
	expired := serviceList(t, b)
	if !expired.ExtensionError || expired.ExtensionCount != 0 {
		t.Fatal("损坏的授权配置未被隔离")
	}
	probe(row.WebURL, testOrigin, 403)
	set(row.ID, testExtension, expired.Generation, 400)
	cleared := operate(t, b, fmt.Sprintf(`{"action":"extensions-clear","generation":%d}`, expired.Generation), 200)
	if cleared.ExtensionError || cleared.ExtensionCount != 0 {
		t.Fatal("无法清除授权")
	}
}

func TestUnifiedExtensionRevocation(t *testing.T) {
	nas := portalNAS(t, t.TempDir())
	stopped := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			http.Redirect(w, r, "https://example.org/", 302)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: test\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(8 * time.Second):
		}
	}))
	defer app.Close()
	_, base := portalClient(t, nas, "1000", t.TempDir())
	st := operate(t, base, fmt.Sprintf(`{"action":"forward-add","target":%q}`, strings.TrimPrefix(app.URL, "http://")), 200)
	f := st.Forwards[0]
	operate(t, base, fmt.Sprintf(`{"action":"extension","id":%q,"target":%q,"generation":%d}`, f.ID, testExtension, st.Generation), 200)
	r := extensionFetch(t, base, f.WebURL, "GET", "/v1/models", testOrigin, nil, 502)
	if r.Header.Get("Location") != "" {
		t.Fatal("转交了上游重定向")
	}
	active := extensionFetch(t, base, f.WebURL, "POST", "/v1/chat/completions", testOrigin, nil, 200)
	defer active.Body.Close()
	operate(t, base, fmt.Sprintf(`{"action":"extensions-clear","generation":%d}`, st.Generation), 200)
	select {
	case <-stopped:
	case <-time.After(4 * time.Second):
		t.Fatal("撤销未停止活动流")
	}
	extensionFetch(t, base, f.WebURL, "GET", "/v1/models", testOrigin, nil, 403)
}
