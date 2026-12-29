package gateway

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSyncGitPushOutcome(t *testing.T) {
	g := New(t.TempDir())
	var calls, status atomic.Int32
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		if req.Method != "GET" || req.URL.Path != "/repo" {
			t.Error("推送异常后只应发起只读核对")
		}
		w.WriteHeader(int(status.Load()))
		fmt.Fprint(w, "private-response")
	}))
	defer srv.Close()
	r := newGitHub("example/demo", "fixture-only")
	r.api = srv.URL + "/repo"
	for _, tc := range []struct {
		desc, line, want    string
		status              int32
		probe, retry, pause bool
	}{
		{"远端拒绝", "!\ta:refs/heads/a\t[remote rejected] (protected branch hook declined)", "拒绝更新引用", 200, false, false, false},
		{"推送前远端变化", "!\ta:refs/heads/a\t[rejected] (fetch first)", "分支已变化", 200, false, true, false},
		{"非快进", "!\ta:refs/heads/a\t[rejected] (non-fast-forward)", "分支已变化", 200, false, true, false},
		{"响应丢失", "", "未能确认", 200, true, true, false},
		{"授权过期", "", "401", 401, true, false, true},
		{"额度用尽", "", "429", 429, true, true, false},
		{"服务中断", "", "503", 503, true, true, false},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			calls.Store(0)
			status.Store(tc.status)
			err := g.gitFailure(t.Context(), g.root, r, "push", "To private-remote\n"+tc.line+"\nprivate-output")
			c := syncConfig{Enabled: true}
			c.finishSync(err, time.Now().Unix())
			if !strings.Contains(c.Detail, tc.want) || strings.Contains(c.Detail, "private-") || (c.RetryAt != 0) != tc.retry || c.Paused != tc.pause || (calls.Load() > 0) != tc.probe || calls.Load() > 1 {
				t.Fatalf("状态或重试不正确，%s，请求次数 %d", c.Detail, calls.Load())
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls.Store(0)
	if g.gitFailure(ctx, g.root, r, "push", "") != context.Canceled || calls.Load() != 0 {
		t.Fatal("取消后仍发起网络诊断")
	}
}

func TestSyncGitDiagnosis(t *testing.T) {
	g := New(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g.syncRuns = map[string]*syncActivity{g.root: {cancel: cancel, step: "读取 GitHub 分支和标签"}}
	r := newGitHub("example/demo", "fixture-only")
	var calls int
	r.client.Transport = lfsTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 20*time.Second || req.Method != "GET" || req.URL.String() != r.api {
			t.Fatal("只读授权核对缺少独立的时间上限或请求目标有误")
		}
		if g.syncRuns[g.root].step != "核对 GitHub 授权和限流" {
			t.Fatal("Git 已退出，仍显示正在传输分支")
		}
		g.cancelRun(g.root)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	err := g.gitFailure(ctx, g.root, r, "fetch", "private-output")
	if err != context.Canceled || calls != 1 {
		t.Fatal("诊断期间取消被误判为网络失败或进行了额外请求")
	}
}

func TestSyncGitDiagnosisTimeout(t *testing.T) {
	for _, verb := range []string{"fetch", "push"} {
		t.Run(verb, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := &Gateway{}
				r := newGitHub("example/demo", "fixture-only")
				r.client.Transport = lfsTransport(func(req *http.Request) (*http.Response, error) {
					<-req.Context().Done()
					return nil, req.Context().Err()
				})
				start := time.Now()
				err := g.gitFailure(t.Context(), "demo", r, verb, "private-output")
				c := syncConfig{Enabled: true}
				c.finishSync(err, time.Now().Unix())
				if time.Since(start) != 20*time.Second || c.Paused || c.RetryAt != c.Last+60 ||
					!strings.Contains(c.Detail, "授权核对超时") || strings.Contains(c.Detail, "private-") ||
					strings.Contains(c.Detail, "未能确认") != (verb == "push") {
					t.Fatalf("只读核对超时后没有保留原操作语义和退避，%s", c.Detail)
				}
			})
		})
	}
}

func TestSyncCancelDuringRequest(t *testing.T) {
	g := New(t.TempDir())
	if g.gitBin == "" {
		t.Skip("需要系统 Git")
	}
	root := filepath.Join(g.root, "1000")
	if _, err := createRepository(root, "1000", command{Name: "Demo", Readme: true}); err != nil {
		t.Fatal(err)
	}
	dir, hub := filepath.Join(root, "Demo.git"), t.TempDir()
	if _, err := g.gitLocal(t.Context(), hub, "init", "--bare", "--initial-branch=main"); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-req.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	g.syncRemote = func(slug, token string) *gitHubRemote {
		r := newGitHub(slug, token)
		r.gitURL, r.api, r.local = hub, srv.URL, true
		return r
	}
	c, _ := loadSync(dir)
	c.Enabled, c.Status, c.Repo = true, "queued", "test/demo"
	box, err := g.secret(true)
	if err != nil {
		t.Fatal(err)
	}
	c.Sealed = base64.StdEncoding.EncodeToString(box.Seal(nil, nil, []byte("fixture-only"), []byte("1000/Demo/test/demo")))
	if err = saveJSON(dir, syncFile, c); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); g.runSync(t.Context(), "1000", "Demo", false) }()
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("未开始同步议题")
	}
	v := g.syncStatus(dir)
	if v.Status != "running" || !strings.Contains(v.Detail, "Issue") || !strings.Contains(v.Detail, "已运行") || strings.Contains(syncSummary(dir).Detail, "Issue") {
		t.Fatal("运行中未显示实时阶段，或将临时阶段写到了磁盘")
	}
	g.cancelRun(dir)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("未及时响应取消")
	}
	v = g.syncStatus(dir)
	if v.Status != "canceled" || v.Attempts != 0 || len(v.History) != 1 || v.History[0].Status != "canceled" || !strings.Contains(v.Detail, "已取消") || strings.Contains(v.Detail, "网络") {
		t.Fatalf("取消误判为失败或退避，%s", v.Detail)
	}
}
