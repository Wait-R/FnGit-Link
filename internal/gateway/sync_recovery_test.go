package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fngitlink/internal/link"
)

func TestSyncBackoff(t *testing.T) {
	now := time.Now().Unix()
	c := syncConfig{Enabled: true}
	for i, delay := range []int64{60, 120, 240, 480, 960, 1800, 1800} {
		c.finishSync(hubHTTPError(&http.Response{StatusCode: 503}, true), now)
		if c.Attempts != i+1 || c.RetryAt != now+delay || c.due(now+delay-1) || !c.due(now+delay) {
			t.Fatalf("异常重试时间 %+v", c)
		}
	}
	c.finishSync(nil, now)
	if c.Attempts != 0 || c.RetryAt != 0 || c.Status != "ok" {
		t.Fatal("成功后没有重置退避状态")
	}
	for _, code := range []int{401, 403} {
		c = syncConfig{Enabled: true}
		c.finishSync(hubHTTPError(&http.Response{StatusCode: code}, true), now)
		if !c.Paused || c.Enabled || c.due(now+3600) || !strings.Contains(c.Detail, strconv.Itoa(code)) {
			t.Fatal("授权错误仍在反复同步")
		}
	}
	c = syncConfig{Enabled: true}
	c.finishSync(hubHTTPError(&http.Response{StatusCode: 403}, false), now)
	if c.Paused || c.RetryAt <= now {
		t.Fatal("临时存储链接被误判为主令牌无效")
	}
	c.finishSync(context.DeadlineExceeded, now)
	if c.Attempts != 2 {
		t.Fatal("超时后未退避")
	}
	h := http.Header{}
	h.Set("Retry-After", time.Unix(now+3000, 0).UTC().Format(http.TimeFormat))
	h.Set("X-RateLimit-Remaining", "0")
	h.Set("X-RateLimit-Reset", strconv.FormatInt(now+3400, 10))
	c.finishSync(hubHTTPError(&http.Response{StatusCode: 403, Header: h}, true), now)
	if !c.Limited || c.RetryAt != now+3400 {
		t.Fatalf("未尊重限流响应头 %+v", c)
	}
	if (syncConfig{}).due(now) {
		t.Fatal("默认状态意外开启同步")
	}
}

func TestSyncRateRecovery(t *testing.T) {
	g := New(t.TempDir())
	if g.gitBin == "" {
		t.Skip("需要系统 Git")
	}
	ctx := t.Context()
	root := filepath.Join(g.root, "1000")
	if _, err := createRepository(root, "1000", command{Name: "Demo", Readme: true}); err != nil {
		t.Fatal(err)
	}
	dir, hub := filepath.Join(root, "Demo.git"), t.TempDir()
	if _, err := g.gitLocal(ctx, hub, "init", "--bare", "--initial-branch=main"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "3600")
			http.Error(w, "private-response", 429)
			return
		}
		fmt.Fprint(w, "[]")
	}))
	defer srv.Close()
	g.syncRemote = func(slug, token string) *gitHubRemote {
		r := newGitHub(slug, token)
		r.gitURL, r.api, r.local = hub, srv.URL, true
		return r
	}
	c, _ := loadSync(dir)
	c.Enabled, c.Status, c.Repo = true, "queued", "test/demo"
	box, e := g.secret(true)
	if e != nil {
		t.Fatal(e)
	}
	c.Sealed = base64.StdEncoding.EncodeToString(box.Seal(nil, nil, []byte("fixture-only"), []byte("1000/Demo/test/demo")))
	if e = saveJSON(dir, syncFile, c); e != nil {
		t.Fatal(e)
	}
	run := func() { g.runSync(ctx, "1000", "Demo", false) }
	run()
	c, e = loadSync(dir)
	if e != nil || !c.Limited || c.RetryAt < c.Last+3599 || calls.Load() != 1 || syncSummary(dir).Next != c.RetryAt || len(c.Refs) == 0 {
		t.Fatalf("限流后仍在发送请求或未保存进度，%d 次", calls.Load())
	}
	raw, _ := os.ReadFile(filepath.Join(dir, syncFile))
	if strings.Contains(string(raw), "private-response") || strings.Contains(string(raw), "fixture-only") {
		t.Fatal("历史包含敏感数据")
	}
	run()
	req := httptest.NewRequest("POST", "https://localhost"+link.Base+"/v1/sync", strings.NewReader(`{"Name":"Demo","Action":"now"}`))
	req.Header.Set("Origin", "https://localhost")
	req.Header.Set("X-FnGit-Origin", "https://localhost")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Trim-Userid", "1000")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 409 || calls.Load() != 1 {
		t.Fatal("调度或手动操作绕过了限流")
	}
	c.RetryAt = time.Now().Unix() - 1
	if e = saveJSON(dir, syncFile, c); e != nil {
		t.Fatal(e)
	}
	run()
	v := syncSummary(dir)
	if v.Status != "ok" || v.Attempts != 0 || v.Next != v.Started+300 || len(v.History) != 2 || v.History[0].Trigger != "自动重试" {
		t.Fatalf("限流恢复失败 %+v", v)
	}
	c, _ = loadSync(dir)
	c.Status = "running"
	if e = saveJSON(dir, syncFile, c); e != nil {
		t.Fatal(e)
	}
	run()
	if v = syncSummary(dir); v.Status != "ok" || v.History[0].Trigger != "中断恢复" {
		t.Fatal("进程异常退出后未恢复")
	}
	c, _ = loadSync(dir)
	c.Status = "queued"
	c.Sealed = "invalid-fixture"
	if e = saveJSON(dir, syncFile, c); e != nil {
		t.Fatal(e)
	}
	run()
	if v = syncSummary(dir); !v.Paused || v.Enabled || v.Next != 0 || !strings.Contains(v.Detail, "凭据") {
		t.Fatal("无法解密时没有暂停")
	}
}

func TestSyncCredentialRecovery(t *testing.T) {
	g := New(t.TempDir())
	if g.gitBin == "" {
		t.Skip("需要系统 Git")
	}
	root, hub := filepath.Join(g.root, "1000"), t.TempDir()
	dir := filepath.Join(root, "Demo.git")
	if _, err := createRepository(root, "1000", command{Name: "Demo", Readme: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.gitLocal(t.Context(), hub, "init", "--bare", "--initial-branch=main"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		if req.Method != "GET" {
			t.Error("重复同步不应写入协作记录")
		}
		if !strings.HasSuffix(req.Header.Get("Authorization"), "fixture-new") {
			http.Error(w, "private-response", http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, "[]")
	}))
	defer srv.Close()
	g.syncRemote = func(slug, token string) *gitHubRemote {
		r := newGitHub(slug, token)
		r.gitURL, r.api, r.local = hub, srv.URL, true
		return r
	}
	enable := func(token string, runs int) syncConfig {
		t.Helper()
		body := fmt.Sprintf(`{"Action":"enable","Name":"Demo","Repo":"test/demo","Token":%q,"Confirm":true,"SkipReleases":true}`, token)
		req := httptest.NewRequest("POST", "https://localhost"+link.Base+"/v1/sync", strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("X-FnGit-Origin", "https://localhost")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Trim-Userid", "1000")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != 200 || strings.Contains(w.Body.String(), token) {
			t.Fatalf("更新授权失败或返回了明文凭据，HTTP %d", w.Code)
		}
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
			// 与写入同步记录的协程共用读写锁，避免 Windows 上轮询打开文件时
			// 正好阻止原子替换。未取得读锁就稍后重试，仍使用原有超时和断言。
			if release := g.locks.take("sync/"+dir, false, true); release != nil {
				g.mu.Lock()
				running := g.syncRuns[dir] != nil
				g.mu.Unlock()
				c, err := loadSync(dir)
				release()
				if !running && err == nil && len(c.History) == runs {
					return c
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("未完成同步")
		return syncConfig{}
	}
	before := enable("fixture-old", 1)
	if !before.Paused || before.Enabled || before.RetryAt != 0 || before.History[0].Sent != 1 ||
		len(before.Refs) != 1 || !strings.Contains(before.Detail, "401") {
		t.Fatal("401 未暂停或丢失了已传输的引用")
	}
	g.runSync(t.Context(), "1000", "Demo", false)
	if calls.Load() != 1 {
		t.Fatal("后台重试了被拒绝的旧凭据")
	}
	after := enable("fixture-new", 2)
	if after.Status != "ok" || !after.Enabled || after.Paused || !after.SkipReleases || after.Sealed == before.Sealed ||
		after.Refs["heads/main"] != before.Refs["heads/main"] || after.History[0].Sent != 0 ||
		after.History[0].Received != 0 || after.History[1].Detail != before.Detail {
		t.Fatal("更新凭据后未沿用已有映射、范围和历史，或重复传输了引用")
	}
	raw, err := os.ReadFile(filepath.Join(dir, syncFile))
	if err != nil || strings.Contains(string(raw), "fixture-") || strings.Contains(string(raw), "private-response") {
		t.Fatal("同步记录不可读或包含明文凭据、响应正文")
	}
}

func TestSyncLostResponse(t *testing.T) {
	g := New(t.TempDir())
	dir := t.TempDir()
	if err := saveTickets(dir, []ticket{
		{Number: 1, Title: "one", Kind: "issues", State: "closed", Comments: []comment{{Body: "reply"}}},
		{Number: 2, Title: "two", Kind: "pulls", State: "open", Head: "topic", Base: "main"},
	}); err != nil {
		t.Fatal(err)
	}
	var issues, pulls []hubIssue
	var comments []hubComment
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		// 远端已经保存，本次响应半途断开。
		lost := func() { w.Header().Set("Content-Length", "200"); fmt.Fprint(w, "{") }
		switch r.Method + " " + r.URL.Path {
		case "GET /issues":
			reply(issues)
		case "GET /pulls":
			reply(pulls)
		case "GET /issues/comments":
			reply(comments)
		case "POST /issues":
			var item hubIssue
			_ = json.NewDecoder(r.Body).Decode(&item)
			item.Number, item.State = 7, "open"
			issues = append(issues, item)
			lost()
		case "PATCH /issues/7":
			_ = json.NewDecoder(r.Body).Decode(&issues[0])
			reply(issues[0])
		case "POST /issues/7/comments":
			item := hubComment{Issue: "/issues/7", ID: 12}
			_ = json.NewDecoder(r.Body).Decode(&item)
			comments = append(comments, item)
			lost()
		case "POST /pulls":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			item := hubIssue{Title: body["title"], Body: body["body"], Number: 8, State: "open"}
			item.Base.Ref, item.Head.Ref, item.Head.Repo.FullName = "main", "topic", "test/demo"
			pulls = append(pulls, item)
			lost()
		default:
			t.Errorf("意外请求 %s", r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	remote := newGitHub("test/demo", "fixture")
	remote.api = srv.URL
	for n := 0; n < 5; n++ {
		cfg, err := loadSync(dir)
		if err != nil {
			t.Fatal(err)
		}
		err = g.syncTickets(t.Context(), "1000", "Demo", dir, remote, &cfg)
		if n < 3 && !hubInterrupted(err) || n >= 3 && err != nil {
			t.Fatalf("第 %d 轮重试异常 %v", n, err)
		}
	}
	if len(issues) != 1 || issues[0].State != "closed" || len(pulls) != 1 || len(comments) != 1 {
		t.Fatal("丢失响应造成重复提交或状态错误")
	}
	list, err := tickets(dir)
	if err != nil || len(list) != 2 || list[0].Remote != 7 || len(list[0].Comments) != 1 || list[0].Comments[0].Remote != 12 || list[1].Remote != 8 {
		t.Fatal("本地映射丢失")
	}
}

func TestSyncAssetRecovery(t *testing.T) {
	dir := t.TempDir()
	data := "sample-data"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	item := hubAsset{Name: "test.bin", ID: 5, Size: int64(len(data)), State: "uploaded", Digest: "sha256:" + digest}
	remote := hubRelease{ID: 1, Assets: []hubAsset{item}}
	local := release{Tag: "v1"}
	c, _ := loadSync(dir)
	var attempts atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/releases/assets/5" {
			t.Error("意外上传或下载")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if attempts.Add(1) == 1 {
			io.WriteString(w, data[:2])
			return
		}
		io.WriteString(w, data)
	}))
	defer srv.Close()
	gh := newGitHub("test/demo", "fixture")
	gh.api = srv.URL
	run := func() error { return gh.syncAssets(t.Context(), dir, &local, remote, &c) }
	if !hubInterrupted(run()) || len(local.Assets) > 0 || len(c.Assets) > 0 {
		t.Fatal("中断时发布了不完整记录")
	}
	if _, e := os.Stat(blobName(dir, "assets", digest)); !os.IsNotExist(e) {
		t.Fatal("发布了不完整附件")
	}
	if run() != nil || run() != nil || attempts.Load() != 2 || len(local.Assets) != 1 || local.Assets[0].SHA256 != digest {
		t.Fatal("附件重试未通过校验或重复下载")
	}
	remote.Assets[0].State = "starter"
	if e := run(); e == nil || !strings.Contains(e.Error(), "未完成") || attempts.Load() != 2 {
		t.Fatal("上传状态不确定时应保留远端记录")
	}
}
