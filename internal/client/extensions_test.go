package client

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testExtension = "abcdefghijklmnopabcdefghijklmnop"
const testOrigin = "chrome-extension://" + testExtension

func extensionFetch(t *testing.T, base, web, method, path, origin string, headers http.Header, code int) *http.Response {
	t.Helper()
	u, err := url.Parse(web)
	must(t, err)
	var body io.Reader
	if method == "POST" {
		body = strings.NewReader(`{"stream":true}`)
	}
	r, err := http.NewRequest(method, base+path, body)
	must(t, err)
	r.Host = u.Host
	if origin != "" {
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Mode", "cors")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Sec-Fetch-Dest", "empty")
	}
	if method == "POST" {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header[http.CanonicalHeaderKey(k)] = v
	}
	cl := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.Do(r)
	must(t, err)
	t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != code {
		t.Fatalf("%s %s 返回 %d，预期 %d", method, path, res.StatusCode, code)
	}
	if code == 403 && res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("拒绝的来源不能得到授权头")
	}
	return res
}
func TestUnifiedExtensionRoutes(t *testing.T) {
	nas := portalNAS(t, t.TempDir())
	_, a := portalClient(t, nas, "1000", t.TempDir())
	_, b := portalClient(t, nas, "1000", t.TempDir())
	var calls atomic.Int32
	release := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		for _, k := range []string{"Origin", "Cookie", "X-FnGit-UI", "X-Trim-Userid", "Referer", "X-HTTP-Method-Override", "Sec-Fetch-Site"} {
			if r.Header.Get(k) != "" {
				t.Errorf("泄露头 %s", k)
			}
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Methods", "DELETE")
		w.Header().Set("Set-Cookie", "token=demo")
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[]}`)
		case "/v1/chat/completions":
			data, _ := io.ReadAll(r.Body)
			if string(data) != `{"stream":true}` || r.Header.Get("Authorization") != "Bearer test" {
				t.Error("对话正文或鉴权丢失")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintln(w, "data: start")
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-time.After(4 * time.Second):
				t.Error("流式首块被缓存")
			}
			fmt.Fprintln(w, "data: [DONE]")
		default:
			http.NotFound(w, r)
		}
	}))
	defer app.Close()
	operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":"%d"}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	st := serviceList(t, b)
	row := st.Forwards[0]
	web := row.WebURL
	path := "/v1/chat/completions"
	pre := http.Header{"Access-Control-Request-Method": {"POST"}, "Access-Control-Request-Headers": {"authorization, Content-Type"}}
	extensionFetch(t, b, web, "GET", "/api/v1/chat/completions", "", nil, 404)
	extensionFetch(t, b, web, "GET", "/v1/models", "", nil, 200)
	extensionFetch(t, b, web, "GET", "/v1/models", testOrigin, nil, 403)
	extensionFetch(t, b, web, "OPTIONS", path, testOrigin, pre, 403)
	extensionFetch(t, b, web, "POST", path, testOrigin, nil, 403)
	if calls.Load() != 2 {
		t.Fatal("拒绝的请求到达了上游")
	}
	t.Log("复现路径错误 404、未授权 GET / OPTIONS / POST 403，普通模型请求 200")
	grant := func(id string, code int) {
		operate(t, b, fmt.Sprintf(`{"action":"extension","id":%q,"target":%q,"generation":%d}`, row.ID, id, st.Generation), code)
	}
	grant(testExtension, 200)
	for _, test := range []struct {
		method, path string
		headers      http.Header
		code         int
	}{
		{"OPTIONS", path, pre, 204}, {"GET", "/v1/models", nil, 200},
		{"POST", path, http.Header{"Authorization": {"Bearer test"}, "Cookie": {"session=test"}}, 200},
	} {
		resp := extensionFetch(t, b, web, test.method, test.path, testOrigin, test.headers, test.code)
		if values := resp.Header.Values("Access-Control-Allow-Origin"); len(values) != 1 || values[0] != testOrigin {
			t.Fatal("未精确授权")
		}
		for _, key := range []string{"Access-Control-Allow-Credentials", "Set-Cookie"} {
			if resp.Header.Get(key) != "" {
				t.Fatal("上游头污染", key)
			}
		}
		if test.method == "OPTIONS" {
			if calls.Load() != 2 || resp.Header.Get("Access-Control-Allow-Methods") != "POST" || !strings.Contains(strings.ToLower(resp.Header.Get("Access-Control-Allow-Headers")), "authorization") {
				t.Fatal("预检异常")
			}
		} else if resp.Header.Get("Access-Control-Allow-Methods") != "" {
			t.Fatal("上游跨域策略泄露")
		}
		if test.method == "POST" {
			rd := bufio.NewReader(resp.Body)
			first, err := rd.ReadString('\n')
			must(t, err)
			close(release)
			rest, err := io.ReadAll(rd)
			must(t, err)
			if first != "data: start\n" || string(rest) != "data: [DONE]\n" {
				t.Fatal("流式内容不完整")
			}
		}
		resp.Body.Close()
	}
	grant("", 200)
	extensionFetch(t, b, web, "GET", "/v1/models", testOrigin, nil, 403)
}
