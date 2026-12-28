package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestForwardProbe(t *testing.T) {
	srv := nas(t)
	_, a := pair(t, srv, "1000")
	client, b := localAt(t, "127.0.0.1:0", t.TempDir())
	client.EnableDesktop()
	connectTestPeer(t, client, b, srv.URL, "1000", nil)
	var hits atomic.Int32
	var status atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("检测请求不应附带凭据")
		}
		if r.Method == "HEAD" && r.RequestURI == "/" {
			w.WriteHeader(405)
			return
		}
		if r.Method != "GET" || r.RequestURI != "/v1/models" {
			t.Error("检测请求路径或方法错误")
		}
		switch code := status.Load(); code {
		case 0:
			fmt.Fprint(w, `{"data":[{"id":"private"},{"id":"private2"}]}`)
		case 302:
			w.Header().Set("Location", "/unexpected")
			w.WriteHeader(302)
		default:
			w.WriteHeader(int(code))
			fmt.Fprint(w, "private")
		}
	}))
	defer mock.Close()
	st := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":%q}`, mock.URL), 200)
	id := st.Forwards[0].ID
	operate(t, b, `{"action":"forward-list"}`, 200)
	probe := func(models bool, want string) {
		t.Helper()
		payload := fmt.Sprintf(`{"action":"forward-probe","ID":%q,"Models":%t}`, id, models)
		req, err := http.NewRequestWithContext(t.Context(), "POST", b+"/api", strings.NewReader(payload))
		must(t, err)
		req.Header.Set("Origin", b)
		req.Header.Set("X-FnGit-UI", "1")
		req.Header.Set("Authorization", "private")
		req.Header.Set("Cookie", "private")
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		var out struct{ Report string }
		must(t, json.NewDecoder(res.Body).Decode(&out))
		if !strings.Contains(out.Report, want) || strings.Contains(out.Report, "private") || strings.Contains(out.Report, id) {
			t.Errorf("检测结果应包含 %s 且不含敏感信息", want)
		}
	}
	operate(t, a, fmt.Sprintf(`{"action":"forward-probe","ID":%q}`, id), 400)
	probe(false, "HTTP 405")
	probe(true, "共 2 项")
	status.Store(401)
	probe(true, "鉴权")
	status.Store(302)
	probe(true, "不会跟随跳转")
	operate(t, a, fmt.Sprintf(`{"action":"forward-toggle","ID":%q,"Enabled":false}`, id), 200)
	probe(true, "HTTP 503")
	operate(t, b, `{"action":"forward-list"}`, 200)
	probe(false, "未发布")
	if client.probePeer(id+"/bad") != nil || hits.Load() != 4 {
		t.Fatal("检测了非预期的目标")
	}
}

func TestForwardProbeLimits(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"data":[]}`, "共 0 项"},
		{`{"data":[{}]}`, "缺少标识"},
		{`{"data":null}`, "未识别"},
		{"<html>", "未识别"},
		{strings.Repeat("x", 1<<20+1), "超过"},
	} {
		res := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}
		if !strings.Contains(probeDetail(res, true), tc.want) {
			t.Errorf("未返回 %s 提示", tc.want)
		}
	}
	srv := nas(t)
	client, base := pair(t, srv, "1000")
	release := make(chan struct{})
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer mock.Close()
	defer close(release)
	st := operate(t, base, fmt.Sprintf(`{"action":"forward-add","target":%q}`, mock.URL), 200)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if !strings.Contains(client.probeForward(ctx, st.Forwards[0].ID, true), "超时") {
		t.Fatal("未正确停止超时检测")
	}
}
