package client

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fngitlink/internal/release"
)

func updatePE() []byte {
	data := make([]byte, 256)
	data[0], data[1] = 'M', 'Z'
	data[0x3c] = 64
	copy(data[64:], "PE\x00\x00")
	data[68], data[69] = 0x64, 0x86
	for i := 128; i < len(data); i++ {
		data[i] = byte(i)
	}
	return data
}

type updateFixture struct {
	t   *testing.T
	srv *httptest.Server
	src *release.Source
	pub ed25519.PublicKey
	key ed25519.PrivateKey

	mu          sync.Mutex
	clock       time.Time
	releases    []release.Release
	assets      map[string]map[string][]byte
	etag        string
	etagSeq     int
	listStatus  int
	listGate    chan struct{}
	ifNoneMatch string
	failAsset   map[string]int
	slowName    string
	chunkDelay  time.Duration
	chunkSize   int
	listCalls   atomic.Int32
	assetCalls  atomic.Int32
}

func newUpdateFixture(t *testing.T) *updateFixture {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &updateFixture{t: t, pub: pub, key: key, clock: time.Unix(1700000000, 0), assets: map[string]map[string][]byte{}, failAsset: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	f.src = release.DefaultSource()
	f.src.Client = f.srv.Client()
	f.src.APIBase, f.src.DownloadBase = f.srv.URL, f.srv.URL
	f.src.AllowHTTP = true
	f.src.AllowedHosts["127.0.0.1"] = true
	f.src.PerPage, f.src.MaxPages = 100, 1
	return f
}

func (f *updateFixture) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clock
}

func (f *updateFixture) advance(d time.Duration) {
	f.mu.Lock()
	f.clock = f.clock.Add(d)
	f.mu.Unlock()
}

func (f *updateFixture) addRelease(version, minFnOS, notes string, payload []byte, opts ...func(*release.Release, *release.Manifest)) release.Manifest {
	f.t.Helper()
	if payload == nil {
		payload = updatePE()
	}
	manifest := release.Manifest{Product: release.Product, Platform: release.Platform, Version: version, MinFnOS: minFnOS, FileName: release.FileName(version), Size: int64(len(payload)), SHA256: release.Digest(payload), Notes: notes}
	rel := release.Release{TagName: release.Tag(version), PublishedAt: "2026-12-30T00:00:00Z", Body: "敏感正文不应出现在错误信息中"}
	for _, opt := range opts {
		if opt != nil {
			opt(&rel, &manifest)
		}
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		f.t.Fatal(err)
	}
	raw = append(raw, '\n')
	sig, err := release.SignManifest(f.key, raw)
	if err != nil {
		f.t.Fatal(err)
	}
	assetName := release.FileName(version)
	assets := map[string][]byte{"update.json": raw, "update.json.sig": []byte(sig), assetName: payload}
	rel.Assets = []release.Asset{
		{Name: "update.json", Size: int64(len(raw)), BrowserDownloadURL: f.src.AssetURL(version, "update.json")},
		{Name: "update.json.sig", Size: int64(len(sig)), BrowserDownloadURL: f.src.AssetURL(version, "update.json.sig")},
		{Name: assetName, Size: int64(len(payload)), BrowserDownloadURL: f.src.AssetURL(version, assetName)},
	}
	f.mu.Lock()
	f.releases = append(f.releases, rel)
	f.assets[release.Tag(version)] = assets
	f.etagSeq++
	f.etag = fmt.Sprintf(`"v%d"`, f.etagSeq)
	f.mu.Unlock()
	return manifest
}

func (f *updateFixture) setServedAsset(version, name string, data []byte) {
	f.mu.Lock()
	f.assets[release.Tag(version)][name] = append([]byte(nil), data...)
	f.mu.Unlock()
}

func (f *updateFixture) setAssetFailure(name string, status int) {
	f.mu.Lock()
	if status == 0 {
		delete(f.failAsset, name)
	} else {
		f.failAsset[name] = status
	}
	f.mu.Unlock()
}

func (f *updateFixture) setListStatus(status int) {
	f.mu.Lock()
	f.listStatus = status
	f.mu.Unlock()
}

func (f *updateFixture) setListGate(gate chan struct{}) {
	f.mu.Lock()
	f.listGate = gate
	f.mu.Unlock()
}

func (f *updateFixture) setSlow(name string, delay time.Duration, chunk int) {
	f.mu.Lock()
	f.slowName = name
	f.chunkDelay = delay
	f.chunkSize = chunk
	f.mu.Unlock()
}

func (f *updateFixture) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/repos/"+release.Repository+"/releases") {
		f.listCalls.Add(1)
		f.mu.Lock()
		gate, status, etag := f.listGate, f.listStatus, f.etag
		f.ifNoneMatch = r.Header.Get("If-None-Match")
		f.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		if status != 0 {
			if status == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "60")
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", "1800000000")
			}
			w.WriteHeader(status)
			fmt.Fprint(w, `{"message":"sensitive-response-body"}`)
			return
		}
		if etag != "" && r.Header.Get("If-None-Match") == etag {
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		f.mu.Lock()
		rels := append([]release.Release(nil), f.releases...)
		f.mu.Unlock()
		data, err := json.Marshal(rels)
		if err != nil {
			http.Error(w, "invalid", 500)
			return
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Write(data)
		return
	}
	prefix := "/" + release.Repository + "/releases/download/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, prefix), "/", 2)
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	f.assetCalls.Add(1)
	f.mu.Lock()
	status := f.failAsset[parts[1]]
	data, ok := f.assets[parts[0]][parts[1]]
	served := append([]byte(nil), data...)
	slowName, delay, chunk := f.slowName, f.chunkDelay, f.chunkSize
	f.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		fmt.Fprint(w, "sensitive-response-body")
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	if slowName != "" && parts[1] == slowName && delay > 0 {
		if chunk <= 0 {
			chunk = 16
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(served)))
		for off := 0; off < len(served); off += chunk {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(delay):
			}
			end := off + chunk
			if end > len(served) {
				end = len(served)
			}
			if _, err := w.Write(served[off:end]); err != nil {
				return
			}
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		return
	}
	w.Write(served)
}

func updateTestClient(t *testing.T, f *updateFixture, current, dir string) (*Client, string, string) {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := NewUnified(ln.Addr().String())
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: c}}
	srv.Start()
	t.Cleanup(func() {
		c.Close()
		srv.Close()
	})
	c.setUpdateStorageWith(dir, f.src, release.NewVerifier(f.pub), current, f.now)
	return c, srv.URL, dir
}

func postUpdateAction(base, body string) (int, []byte, error) {
	req, err := http.NewRequest("POST", base+"/api", strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Origin", base)
	req.Header.Set("X-FnGit-UI", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	return res.StatusCode, data, err
}

func updateStatusOf(t *testing.T, base string) *UpdateStatus {
	t.Helper()
	st := operate(t, base, `{"action":"update-status"}`, 200)
	if st.Update == nil {
		t.Fatal("Status.Update 为空")
	}
	return st.Update
}

func waitUpdate(t *testing.T, c *Client, what string, pred func(*UpdateStatus) bool) *UpdateStatus {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	var last *UpdateStatus
	for time.Now().Before(deadline) {
		if st := c.status().Update; st != nil {
			copyStatus := *st
			last = &copyStatus
			if pred(last) {
				return last
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待更新状态超时(%s): %+v", what, last)
	return nil
}

func checkSettled(t *testing.T, c *Client, base string) *UpdateStatus {
	t.Helper()
	operate(t, base, `{"action":"update-check"}`, 200)
	return waitUpdate(t, c, "检查结束", func(u *UpdateStatus) bool { return !u.Checking && u.Phase != "checking" })
}

func setUpdateSettingsAction(t *testing.T, base string, s UpdateSettings) *UpdateStatus {
	t.Helper()
	body, err := json.Marshal(map[string]any{"action": "update-settings", "Settings": s})
	if err != nil {
		t.Fatal(err)
	}
	st := operate(t, base, string(body), 200)
	if st.Update == nil {
		t.Fatal("Status.Update 为空")
	}
	return st.Update
}

func waitActive(t *testing.T, c *Client, positive bool) int64 {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	var last int64
	for time.Now().Before(deadline) {
		if st := c.status().Update; st != nil {
			last = st.ActiveConnections
			if (positive && last > 0) || (!positive && last == 0) {
				return last
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("活动连接计数等待超时(positive=%v): %d", positive, last)
	return last
}

func TestUpdateSettingsDefaultsAndPersist(t *testing.T) {
	f := newUpdateFixture(t)
	_, base, dir := updateTestClient(t, f, "0.3.1", "")
	st := updateStatusOf(t, base)
	if !st.Enabled || st.CurrentVersion != "0.3.1" || st.Phase != "idle" || st.HasUpdate || st.Ready || st.Checking || st.Downloading || st.LastCheck != 0 || st.LastAttempt != 0 || st.LastError != "" || st.ActiveConnections != 0 {
		t.Fatalf("初始状态不符: %+v", st)
	}
	wantDefault := UpdateSettings{AutoCheck: true, AutoDownload: true, AutoInstall: false, StableOnly: true, DelayOnActive: true}
	if st.Settings != wantDefault {
		t.Fatalf("默认设置不符: %+v", st.Settings)
	}
	operate(t, base, `{"action":"update-settings"}`, 400)
	custom := UpdateSettings{AutoCheck: false, AutoDownload: false, AutoInstall: true, StableOnly: false, DelayOnActive: false}
	st = setUpdateSettingsAction(t, base, custom)
	if st.Settings != custom {
		t.Fatalf("设置未生效: %+v", st.Settings)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved UpdateSettings
	if err := json.Unmarshal(raw, &saved); err != nil || saved != custom {
		t.Fatalf("settings.json 不符: %v %s", err, raw)
	}
	_, base2, _ := updateTestClient(t, f, "0.3.1", dir)
	if got := updateStatusOf(t, base2); got.Settings != custom {
		t.Fatalf("重启后设置未保留: %+v", got.Settings)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	_, base3, _ := updateTestClient(t, f, "0.3.1", dir)
	if got := updateStatusOf(t, base3); got.Settings != wantDefault {
		t.Fatalf("损坏设置应回落默认值: %+v", got.Settings)
	}
}

func TestUpdateDisabledVersion(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.3.2", "0.3.0", "说明", nil, nil)
	for _, current := range []string{"开发版", "0.3", "v0.3.1", ""} {
		_, base, _ := updateTestClient(t, f, current, "")
		st := updateStatusOf(t, base)
		if st.Enabled || st.Phase != "disabled" || st.CurrentVersion != current {
			t.Fatalf("无效版本 %q 应禁用: %+v", current, st)
		}
		operate(t, base, `{"action":"update-check"}`, 200)
		operate(t, base, `{"action":"update-download"}`, 200)
		operate(t, base, `{"action":"update-prepare"}`, 200)
		time.Sleep(30 * time.Millisecond)
	}
	if f.listCalls.Load() != 0 {
		t.Fatalf("禁用时不应访问网络，实际 %d 次", f.listCalls.Load())
	}
	c := NewUnified("127.0.0.1:19599")
	defer c.Close()
	if c.status().Update != nil {
		t.Fatal("未配置更新目录时 Update 应为 nil")
	}
}

func TestUpdateDiscoverSelection(t *testing.T) {
	f := newUpdateFixture(t)
	payload := updatePE()
	f.addRelease("0.3.1-2", "0.3.0", "预发布2", payload, func(r *release.Release, m *release.Manifest) { r.Prerelease = true })
	f.addRelease("0.3.1-10", "0.3.0", "预发布10", payload, func(r *release.Release, m *release.Manifest) { r.Prerelease = true })
	high := f.addRelease("0.3.2", "0.3.0", "稳定版本", payload, nil)
	f.addRelease("0.4.0", "0.4.0", "需要更高飞牛版本", payload, nil)
	f.addRelease("0.9.0", "0.3.0", "草稿", payload, func(r *release.Release, m *release.Manifest) { r.Draft = true })
	f.addRelease("0.8.0", "0.3.0", "预发布", payload, func(r *release.Release, m *release.Manifest) { r.Prerelease = true })
	f.addRelease("0.6.0", "0.3.0", "其他项目标签", payload, func(r *release.Release, m *release.Manifest) { r.TagName = "gateway-fnos-v0.6.0" })
	f.addRelease("0.5.0", "0.3.0", "旧项目标签", payload, func(r *release.Release, m *release.Manifest) { r.TagName = "v0.5.0" })
	c, base, _ := updateTestClient(t, f, "0.3.1", "")
	settings := UpdateSettings{AutoCheck: true, AutoDownload: false, AutoInstall: false, StableOnly: true, DelayOnActive: true}
	setUpdateSettingsAction(t, base, settings)
	st := checkSettled(t, c, base)
	if !st.HasUpdate || st.LatestVersion != "0.3.2" || st.LatestMinFnOS != "0.3.0" || st.Requirement == "" || st.Notes != high.Notes || st.Size != high.Size || st.SHA256 != high.SHA256 || st.GitHubURL != f.src.AssetURL("0.3.2", release.FileName("0.3.2")) {
		t.Fatalf("未选中最高稳定候选: %+v", st)
	}
	if st.Ready || st.Phase != "available" || st.LastError != "" || st.LastCheck != f.now().Unix() || st.LastAttempt != f.now().Unix() {
		t.Fatalf("发现更新状态不符: %+v", st)
	}
	// 关闭 StableOnly 后应看到预发布版本；即使服务端 ETag 未变也必须重新拉取列表。
	settings.StableOnly = false
	setUpdateSettingsAction(t, base, settings)
	st = checkSettled(t, c, base)
	if !st.HasUpdate || st.LatestVersion != "0.8.0" {
		t.Fatalf("未选中预发布最高版本: %+v", st)
	}
	settings.StableOnly = true
	setUpdateSettingsAction(t, base, settings)
	st = checkSettled(t, c, base)
	if !st.HasUpdate || st.LatestVersion != "0.3.2" {
		t.Fatalf("恢复 StableOnly 后候选不符: %+v", st)
	}
	// 不降级、同版本不更新。
	f2 := newUpdateFixture(t)
	f2.addRelease("0.3.0", "0.3.0", "旧版", nil, nil)
	c2, base2, _ := updateTestClient(t, f2, "0.3.1", "")
	st = checkSettled(t, c2, base2)
	if st.HasUpdate || st.Phase != "upToDate" || st.LatestVersion != "" || st.LatestMinFnOS != "" || st.SHA256 != "" || st.Size != 0 || st.Notes != "" || st.GitHubURL != "" {
		t.Fatalf("低版本不应提示更新: %+v", st)
	}
	f2.advance(5 * time.Second)
	f2.addRelease("0.3.1", "0.3.0", "同版本", nil, nil)
	st = checkSettled(t, c2, base2)
	if st.HasUpdate || st.Phase != "upToDate" || st.LatestVersion != "" || st.LastCheck != f2.now().Unix() {
		t.Fatalf("同版本不应更新: %+v", st)
	}
	if st.Settings != (UpdateSettings{AutoCheck: true, AutoDownload: true, AutoInstall: false, StableOnly: true, DelayOnActive: true}) {
		t.Fatalf("默认设置意外变化: %+v", st.Settings)
	}
}

func TestUpdateAutoDownloadAndRestart(t *testing.T) {
	f := newUpdateFixture(t)
	payload := updatePE()
	manifest := f.addRelease("0.3.2", "0.3.0", "更新说明A", payload, nil)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	operate(t, base, `{"action":"update-check"}`, 200)
	st := waitUpdate(t, c, "下载完成", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Ready && u.Phase == "ready"
	})
	stagedPath := filepath.Join(dir, "staged", "0.3.2", release.FileName("0.3.2"))
	if !st.HasUpdate || st.LatestVersion != "0.3.2" || st.LatestMinFnOS != "0.3.0" || st.Notes != "更新说明A" || st.Size != int64(len(payload)) || st.SHA256 != release.Digest(payload) || st.StagedPath != stagedPath || st.Downloaded != int64(len(payload)) || st.LastError != "" || st.LastCheck == 0 || st.LastAttempt == 0 {
		t.Fatalf("下载成功状态不符: %+v", st)
	}
	if st.SHA256 != manifest.SHA256 {
		t.Fatal("SHA256 不一致")
	}
	exe, err := os.ReadFile(stagedPath)
	if err != nil || !bytes.Equal(exe, payload) {
		t.Fatalf("安装包内容错误: %v", err)
	}
	for _, name := range []string{"update.json", "update.json.sig"} {
		if info, err := os.Stat(filepath.Join(filepath.Dir(stagedPath), name)); err != nil || info.Size() == 0 {
			t.Fatalf("缺少 %s: %v", name, err)
		}
	}
	state := loadUpdateState(dir)
	if state.LastCheck != st.LastCheck || state.LastAttempt != st.LastAttempt || state.ETag == "" || len(state.Candidates) != 1 || state.Candidates[0].Version != "0.3.2" {
		t.Fatalf("state.json 不符: %+v", state)
	}
	// 重启：不联网、不启动下载，读回设置/状态/缓存包。
	before := f.listCalls.Load()
	c2, base2, _ := updateTestClient(t, f, "0.3.1", dir)
	st2 := updateStatusOf(t, base2)
	if f.listCalls.Load() != before {
		t.Fatal("重启读取状态不应联网")
	}
	if !st2.Enabled || !st2.HasUpdate || !st2.Ready || st2.Phase != "ready" || st2.LatestVersion != "0.3.2" || st2.StagedPath != stagedPath || st2.Downloaded != int64(len(payload)) || st2.LastCheck != st.LastCheck || st2.LastAttempt != st.LastAttempt || st2.LastError != "" || st2.InstallResult != nil {
		t.Fatalf("重启后状态不符: %+v", st2)
	}
	// 完整复验成功。
	st2 = operate(t, base2, `{"action":"update-prepare"}`, 200).Update
	if st2 == nil || !st2.Ready || st2.StagedPath != stagedPath || st2.LastError != "" || st2.Phase != "ready" {
		t.Fatalf("复验成功状态不符: %+v", st2)
	}
	// 篡改安装包后复验失败，Ready 清除但 HasUpdate 保留。
	bad := append([]byte(nil), exe...)
	bad[len(bad)-1] ^= 0xff
	if err := os.WriteFile(stagedPath, bad, 0600); err != nil {
		t.Fatal(err)
	}
	st2 = operate(t, base2, `{"action":"update-prepare"}`, 200).Update
	if st2 == nil || st2.Ready || st2.StagedPath != "" || st2.LastError == "" || !st2.HasUpdate || st2.LatestVersion != "0.3.2" || st2.Phase != "failed" {
		t.Fatalf("复验失败状态不符: %+v", st2)
	}
	// 再下载恢复。
	operate(t, base2, `{"action":"update-download"}`, 200)
	st2 = waitUpdate(t, c2, "重试下载完成", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Ready && u.Phase == "ready" && u.LastError == ""
	})
	if st2.StagedPath != stagedPath || st2.Downloaded != int64(len(payload)) {
		t.Fatalf("重试下载状态不符: %+v", st2)
	}
	if again, err := os.ReadFile(stagedPath); err != nil || !bytes.Equal(again, payload) {
		t.Fatalf("重试后安装包错误: %v", err)
	}
	// update-status 刷新文件存在性：删除安装包后 Ready 清除，HasUpdate 保留。
	if err := os.Remove(stagedPath); err != nil {
		t.Fatal(err)
	}
	st2 = updateStatusOf(t, base2)
	if st2.Ready || st2.StagedPath != "" || !st2.HasUpdate || st2.LatestVersion != "0.3.2" || st2.LastError == "" || st2.Phase != "available" {
		t.Fatalf("文件丢失快照不符: %+v", st2)
	}
}

func TestUpdateAutoDownloadSettingAndDownloadAction(t *testing.T) {
	f := newUpdateFixture(t)
	payload := updatePE()
	f.addRelease("0.3.2", "0.3.0", "说明", payload, nil)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	settings := UpdateSettings{AutoCheck: true, AutoDownload: false, AutoInstall: false, StableOnly: true, DelayOnActive: true}
	setUpdateSettingsAction(t, base, settings)
	st := checkSettled(t, c, base)
	if !st.HasUpdate || st.Ready || st.Phase != "available" || st.Downloaded != 0 || st.StagedPath != "" {
		t.Fatalf("关闭自动下载时不应缓存: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "staged", "0.3.2", release.FileName("0.3.2"))); !os.IsNotExist(err) {
		t.Fatalf("关闭自动下载时不应写安装包: %v", err)
	}
	// 手动 update-download 启动后台下载，立即返回并显示 Downloading。
	f.setSlow(release.FileName("0.3.2"), 15*time.Millisecond, 8)
	resp := operate(t, base, `{"action":"update-download"}`, 200).Update
	if resp == nil || (!resp.Downloading && !resp.Ready) {
		t.Fatalf("下载动作未启动: %+v", resp)
	}
	st = waitUpdate(t, c, "手动下载完成", func(u *UpdateStatus) bool {
		return !u.Downloading && u.Ready && u.Phase == "ready"
	})
	if st.Downloaded != int64(len(payload)) || st.StagedPath == "" {
		t.Fatalf("手动下载结果不符: %+v", st)
	}
	// 重启后通过 settings 关->开 AutoDownload 触发下载。
	f2 := newUpdateFixture(t)
	f2.addRelease("0.3.3", "0.3.0", "说明2", payload, nil)
	c2, base2, _ := updateTestClient(t, f2, "0.3.1", "")
	settings2 := UpdateSettings{AutoCheck: true, AutoDownload: false, AutoInstall: false, StableOnly: true, DelayOnActive: true}
	setUpdateSettingsAction(t, base2, settings2)
	st = checkSettled(t, c2, base2)
	if !st.HasUpdate || st.Ready || st.Phase != "available" {
		t.Fatalf("未就绪状态不符: %+v", st)
	}
	settings2.AutoDownload = true
	resp = setUpdateSettingsAction(t, base2, settings2)
	if !resp.Downloading && !resp.Ready {
		t.Fatalf("开启自动下载后未触发下载: %+v", resp)
	}
	st = waitUpdate(t, c2, "设置触发下载完成", func(u *UpdateStatus) bool {
		return !u.Downloading && u.Ready && u.Phase == "ready"
	})
	if st.LatestVersion != "0.3.3" || st.Downloaded != int64(len(payload)) {
		t.Fatalf("设置触发下载结果不符: %+v", st)
	}
}

func TestUpdateDownloadRejectsBadPackage(t *testing.T) {
	payload := updatePE()
	cases := []struct {
		name  string
		setup func(f *updateFixture)
	}{
		{"摘要不符", func(f *updateFixture) {
			f.addRelease("0.3.2", "0.3.0", "摘要错误", payload, func(r *release.Release, m *release.Manifest) {
				m.SHA256 = strings.Repeat("0", 64)
			})
		}},
		{"大小不符", func(f *updateFixture) {
			f.addRelease("0.3.2", "0.3.0", "大小错误", payload, nil)
			f.setServedAsset("0.3.2", release.FileName("0.3.2"), payload[:len(payload)-1])
		}},
		{"非PE", func(f *updateFixture) {
			f.addRelease("0.3.2", "0.3.0", "非PE", []byte("this is not a PE executable"), nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newUpdateFixture(t)
			tc.setup(f)
			c, base, dir := updateTestClient(t, f, "0.3.1", "")
			operate(t, base, `{"action":"update-check"}`, 200)
			st := waitUpdate(t, c, "下载失败", func(u *UpdateStatus) bool {
				return !u.Checking && !u.Downloading && u.Phase == "failed" && u.LastError != ""
			})
			if !st.HasUpdate || st.LatestVersion != "0.3.2" || st.Ready || st.StagedPath != "" || st.Downloaded != 0 || st.LastCheck == 0 {
				t.Fatalf("失败后状态不符: %+v", st)
			}
			if strings.Contains(st.LastError, "http") || strings.Contains(st.LastError, "sensitive") || strings.Contains(st.LastError, "500") {
				t.Fatalf("错误信息泄露细节: %q", st.LastError)
			}
			stageDir := filepath.Join(dir, "staged", "0.3.2")
			if entries, err := os.ReadDir(stageDir); err == nil && len(entries) != 0 {
				t.Fatalf("失败后临时文件未清理: %v", entries)
			}
		})
	}
}

func TestUpdateDownloadRetryAfterFailure(t *testing.T) {
	f := newUpdateFixture(t)
	payload := updatePE()
	manifest := f.addRelease("0.3.2", "0.3.0", "说明", payload, nil)
	f.setAssetFailure(release.FileName("0.3.2"), http.StatusInternalServerError)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	operate(t, base, `{"action":"update-check"}`, 200)
	st := waitUpdate(t, c, "下载失败", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Phase == "failed" && u.LastError != ""
	})
	if !st.HasUpdate || st.LatestVersion != "0.3.2" || st.Ready || st.LastError == "" || strings.Contains(st.LastError, "sensitive") {
		t.Fatalf("失败后应保留 HasUpdate: %+v", st)
	}
	f.setAssetFailure(release.FileName("0.3.2"), 0)
	operate(t, base, `{"action":"update-download"}`, 200)
	st = waitUpdate(t, c, "重试成功", func(u *UpdateStatus) bool {
		return !u.Downloading && u.Ready && u.Phase == "ready"
	})
	if st.LastError != "" || st.Downloaded != manifest.Size || st.SHA256 != manifest.SHA256 {
		t.Fatalf("重试结果不符: %+v", st)
	}
	data, err := os.ReadFile(filepath.Join(dir, "staged", "0.3.2", release.FileName("0.3.2")))
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("重试安装包错误: %v", err)
	}
}

func TestUpdateFailedNewerDownloadPreservesFile(t *testing.T) {
	f := newUpdateFixture(t)
	payload1, payload2 := updatePE(), updatePE()
	payload2 = append(payload2, make([]byte, 64)...)
	f.addRelease("0.3.2", "0.3.0", "旧版", payload1, nil)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	operate(t, base, `{"action":"update-check"}`, 200)
	st := waitUpdate(t, c, "旧版下载成功", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Ready && u.Phase == "ready"
	})
	oldPath := filepath.Join(dir, "staged", "0.3.2", release.FileName("0.3.2"))
	if st.StagedPath != oldPath {
		t.Fatalf("旧包路径错误: %+v", st)
	}
	f.addRelease("0.3.3", "0.3.0", "新版", payload2, nil)
	f.setAssetFailure(release.FileName("0.3.3"), http.StatusBadGateway)
	operate(t, base, `{"action":"update-check"}`, 200)
	st = waitUpdate(t, c, "新版下载失败", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Phase == "failed" && u.LatestVersion == "0.3.3" && u.LastError != ""
	})
	if !st.HasUpdate || st.Ready || st.StagedPath != "" || st.Downloaded != 0 || st.Size != int64(len(payload2)) {
		t.Fatalf("失败后旧包不能冒充新候选: %+v", st)
	}
	if data, err := os.ReadFile(oldPath); err != nil || !bytes.Equal(data, payload1) {
		t.Fatalf("旧安装包被破坏: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "staged", "0.3.3")); err == nil && len(entries) != 0 {
		t.Fatalf("新版临时文件未清理: %v", entries)
	}
	f.setAssetFailure(release.FileName("0.3.3"), 0)
	operate(t, base, `{"action":"update-download"}`, 200)
	st = waitUpdate(t, c, "新版下载成功", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Ready && u.Phase == "ready" && u.LatestVersion == "0.3.3"
	})
	newPath := filepath.Join(dir, "staged", "0.3.3", release.FileName("0.3.3"))
	if st.StagedPath != newPath || st.Downloaded != int64(len(payload2)) || st.LastError != "" {
		t.Fatalf("新版下载结果不符: %+v", st)
	}
	if data, err := os.ReadFile(newPath); err != nil || !bytes.Equal(data, payload2) {
		t.Fatalf("新安装包错误: %v", err)
	}
}

func TestUpdateCancelDownloadPreservesFile(t *testing.T) {
	f := newUpdateFixture(t)
	payload1, payload2 := updatePE(), updatePE()
	payload2 = append(payload2, bytes.Repeat([]byte{7}, 256)...)
	f.addRelease("0.3.2", "0.3.0", "旧版", payload1, nil)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	operate(t, base, `{"action":"update-check"}`, 200)
	st := waitUpdate(t, c, "旧版下载成功", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Ready && u.Phase == "ready"
	})
	oldPath := filepath.Join(dir, "staged", "0.3.2", release.FileName("0.3.2"))
	f.addRelease("0.3.3", "0.3.0", "新版", payload2, nil)
	f.setSlow(release.FileName("0.3.3"), 25*time.Millisecond, 8)
	operate(t, base, `{"action":"update-check"}`, 200)
	waitUpdate(t, c, "下载中", func(u *UpdateStatus) bool {
		return u.Downloading && u.Downloaded > 0 && u.LatestVersion == "0.3.3"
	})
	c.Close()
	st = c.status().Update
	if st == nil || st.Downloading || st.Ready || st.StagedPath != "" || st.Downloaded != 0 || !st.HasUpdate || st.LatestVersion != "0.3.3" || st.LastError == "" || st.Phase != "failed" {
		t.Fatalf("取消后状态不符: %+v", st)
	}
	if data, err := os.ReadFile(oldPath); err != nil || !bytes.Equal(data, payload1) {
		t.Fatalf("取消后旧包被破坏: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "staged", "0.3.3", release.FileName("0.3.3")+".part")); !os.IsNotExist(err) {
		t.Fatalf("取消后 .part 未删除: %v", err)
	}
}

func TestUpdateCheckConditionalAndErrors(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.3.2", "0.3.0", "说明", updatePE(), nil)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	settings := UpdateSettings{AutoCheck: true, AutoDownload: false, AutoInstall: false, StableOnly: true, DelayOnActive: true}
	setUpdateSettingsAction(t, base, settings)
	t0 := f.now().Unix()
	st := checkSettled(t, c, base)
	if !st.HasUpdate || st.LatestVersion != "0.3.2" || st.LastCheck != t0 || st.LastAttempt != t0 || st.LastError != "" || st.Phase != "available" {
		t.Fatalf("首次检查状态不符: %+v", st)
	}
	firstList := f.listCalls.Load()
	firstAssets := f.assetCalls.Load()
	if firstList != 1 || firstAssets == 0 {
		t.Fatalf("请求次数不符: list=%d assets=%d", firstList, firstAssets)
	}
	// 第二次检查应带 If-None-Match 并处理 304。
	f.advance(10 * time.Second)
	st = checkSettled(t, c, base)
	f.mu.Lock()
	inm := f.ifNoneMatch
	f.mu.Unlock()
	if inm != `"v1"` {
		t.Fatalf("未发送 ETag 条件请求: %q", inm)
	}
	if !st.HasUpdate || st.LatestVersion != "0.3.2" || st.LastCheck != t0+10 || st.LastAttempt != t0+10 || st.Phase != "available" || st.LastError != "" {
		t.Fatalf("304 后状态不符: %+v", st)
	}
	if f.listCalls.Load() != firstList+1 || f.assetCalls.Load() != firstAssets {
		t.Fatalf("304 不应重新下载清单: list=%d assets=%d", f.listCalls.Load(), f.assetCalls.Load())
	}
	// 限流。
	f.setListStatus(http.StatusTooManyRequests)
	f.advance(5 * time.Second)
	st = checkSettled(t, c, base)
	if st.LastError != "GitHub 请求受限，请稍后重试" || st.Phase != "failed" || !st.HasUpdate || st.LatestVersion != "0.3.2" || st.LastCheck != t0+10 || st.LastAttempt != t0+15 || st.Ready || st.StagedPath != "" {
		t.Fatalf("限流状态不符: %+v", st)
	}
	if strings.Contains(st.LastError, "sensitive") || strings.Contains(st.LastError, "http") {
		t.Fatalf("限流错误泄露细节: %q", st.LastError)
	}
	// 网络/服务端失败。
	f.setListStatus(http.StatusInternalServerError)
	f.advance(5 * time.Second)
	st = checkSettled(t, c, base)
	if st.LastError == "" || st.LastError == "GitHub 请求受限，请稍后重试" || strings.Contains(st.LastError, "http") || strings.Contains(st.LastError, "sensitive") || strings.Contains(st.LastError, "500") || st.Phase != "failed" || !st.HasUpdate || st.LatestVersion != "0.3.2" || st.LastCheck != t0+10 || st.LastAttempt != t0+20 {
		t.Fatalf("网络失败状态不符: %+v", st)
	}
	// 恢复后 304 成功清空 LastError 并更新 LastCheck。
	f.setListStatus(0)
	f.advance(5 * time.Second)
	st = checkSettled(t, c, base)
	if st.LastError != "" || st.Phase != "available" || !st.HasUpdate || st.LatestVersion != "0.3.2" || st.LastCheck != t0+25 || st.LastAttempt != t0+25 {
		t.Fatalf("恢复后状态不符: %+v", st)
	}
	if f.listCalls.Load() != firstList+4 || f.assetCalls.Load() != firstAssets {
		t.Fatalf("失败与 304 不应额外下载附件: list=%d assets=%d", f.listCalls.Load(), f.assetCalls.Load())
	}
	state := loadUpdateState(dir)
	if state.LastCheck != t0+25 || state.LastAttempt != t0+25 || state.ETag != `"v1"` || len(state.Candidates) != 1 || state.Candidates[0].Version != "0.3.2" || state.LastError != "" {
		t.Fatalf("state.json 不符: %+v", state)
	}
}

func TestUpdateConcurrentCheckSingleFlight(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.3.2", "0.3.0", "说明", updatePE(), nil)
	gate := make(chan struct{})
	f.setListGate(gate)
	c, base, _ := updateTestClient(t, f, "0.3.1", "")
	settings := UpdateSettings{AutoCheck: true, AutoDownload: false, AutoInstall: false, StableOnly: true, DelayOnActive: true}
	setUpdateSettingsAction(t, base, settings)
	type result struct {
		code int
		body []byte
		err  error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			code, body, err := postUpdateAction(base, `{"action":"update-check"}`)
			results <- result{code, body, err}
		}()
	}
	close(start)
	for i := 0; i < 2; i++ {
		select {
		case r := <-results:
			if r.err != nil || r.code != 200 {
				t.Fatalf("并发 update-check 响应错误: %d %v %s", r.code, r.err, r.body)
			}
			var st Status
			if err := json.Unmarshal(r.body, &st); err != nil || st.Update == nil || !st.Update.Checking {
				t.Fatalf("update-check 应异步立即返回: %v %s", err, r.body)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("update-check 未在检查完成前立即返回")
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for f.listCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.listCalls.Load() != 1 {
		t.Fatalf("并发检查应只发一次请求: %d", f.listCalls.Load())
	}
	time.Sleep(60 * time.Millisecond)
	if f.listCalls.Load() != 1 {
		t.Fatalf("重复触发检查: %d", f.listCalls.Load())
	}
	close(gate)
	st := waitUpdate(t, c, "合并检查完成", func(u *UpdateStatus) bool {
		return !u.Checking && u.HasUpdate && u.LatestVersion == "0.3.2"
	})
	if f.listCalls.Load() != 1 || st.LastAttempt == 0 || st.LastError != "" {
		t.Fatalf("单飞结果不符: calls=%d state=%+v", f.listCalls.Load(), st)
	}
}

func TestUpdateInstallResultAndJSONContract(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.3.2", "0.3.0", "说明", updatePE(), nil)
	_, base, dir := updateTestClient(t, f, "0.3.1", "")
	st := updateStatusOf(t, base)
	if st.InstallResult != nil {
		t.Fatalf("result.json 不存在时应为 nil: %+v", st.InstallResult)
	}
	resultPath := filepath.Join(dir, "result.json")
	resultRaw := `{"version":"0.3.2","ok":true,"rolledBack":false,"message":"更新完成","time":1760000000}`
	if err := os.WriteFile(resultPath, []byte(resultRaw), 0600); err != nil {
		t.Fatal(err)
	}
	st = updateStatusOf(t, base)
	if st.InstallResult == nil || st.InstallResult.Version != "0.3.2" || !st.InstallResult.OK || st.InstallResult.RolledBack || st.InstallResult.Message != "更新完成" || st.InstallResult.Time != 1760000000 {
		t.Fatalf("InstallResult 读取错误: %+v", st.InstallResult)
	}
	code, body, err := postUpdateAction(base, `{"action":"update-status"}`)
	if err != nil || code != 200 {
		t.Fatalf("update-status 失败: %d %v", code, err)
	}
	if !strings.Contains(string(body), `"InstallResult":{"version":"0.3.2","ok":true,"rolledBack":false,"message":"更新完成","time":1760000000}`) {
		t.Fatalf("InstallResult JSON 契约不符: %s", body)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Update", "Redirect", "AccountID", "Rate", "Online"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("响应缺少字段 %s: %s", key, body)
		}
	}
	var updateRaw map[string]json.RawMessage
	if err := json.Unmarshal(raw["Update"], &updateRaw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Enabled", "CurrentVersion", "HasUpdate", "Ready", "Checking", "Downloading", "Phase", "LatestVersion", "LatestMinFnOS", "Notes", "Size", "SHA256", "GitHubURL", "Downloaded", "StagedPath", "ActiveConnections", "LastCheck", "LastAttempt", "LastError", "Settings", "InstallResult"} {
		if _, ok := updateRaw[key]; !ok {
			t.Fatalf("Update 缺少字段 %s: %s", key, raw["Update"])
		}
	}
	var settingsRaw map[string]json.RawMessage
	if err := json.Unmarshal(updateRaw["Settings"], &settingsRaw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"AutoCheck", "AutoDownload", "AutoInstall", "StableOnly", "DelayOnActive"} {
		if _, ok := settingsRaw[key]; !ok {
			t.Fatalf("Settings 缺少字段 %s", key)
		}
	}
	if err := os.WriteFile(resultPath, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if st = updateStatusOf(t, base); st.InstallResult != nil {
		t.Fatalf("损坏 result.json 应忽略: %+v", st.InstallResult)
	}
	if err := os.Remove(resultPath); err != nil {
		t.Fatal(err)
	}
	if st = updateStatusOf(t, base); st.InstallResult != nil {
		t.Fatalf("删除 result.json 后应为 nil: %+v", st.InstallResult)
	}
	// 启动时读取 result.json，不依赖 update-status 刷新。
	if err := os.WriteFile(resultPath, []byte(`{"version":"0.3.3","ok":false,"rolledBack":true,"message":"已回退","time":1760000001}`), 0600); err != nil {
		t.Fatal(err)
	}
	c2, _, _ := updateTestClient(t, f, "0.3.1", dir)
	settled := c2.status().Update
	if settled == nil || settled.InstallResult == nil || settled.InstallResult.Version != "0.3.3" || settled.InstallResult.OK || !settled.InstallResult.RolledBack || settled.InstallResult.Message != "已回退" || settled.InstallResult.Time != 1760000001 {
		t.Fatalf("启动读取 InstallResult 失败: %+v", settled)
	}
}

func TestUpdateRestartRejectsCorruptStaged(t *testing.T) {
	f := newUpdateFixture(t)
	payload := updatePE()
	f.addRelease("0.3.2", "0.3.0", "说明", payload, nil)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	operate(t, base, `{"action":"update-check"}`, 200)
	st := waitUpdate(t, c, "下载完成", func(u *UpdateStatus) bool {
		return !u.Checking && !u.Downloading && u.Ready && u.Phase == "ready"
	})
	stagedPath := st.StagedPath
	bad := append([]byte(nil), payload...)
	bad[0] = 'X'
	if err := os.WriteFile(stagedPath, bad, 0600); err != nil {
		t.Fatal(err)
	}
	_, base2, _ := updateTestClient(t, f, "0.3.1", dir)
	st2 := updateStatusOf(t, base2)
	if st2.Ready || st2.StagedPath != "" || !st2.HasUpdate || st2.LatestVersion != "0.3.2" || st2.LatestMinFnOS != "0.3.0" || st2.Phase != "available" {
		t.Fatalf("重启应丢弃失效缓存: %+v", st2)
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("损坏缓存应被移除: %v", err)
	}
	// 损坏 state.json 时忽略而不崩溃，重新开始检查。
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	_, base3, _ := updateTestClient(t, f, "0.3.1", dir)
	st3 := updateStatusOf(t, base3)
	if !st3.Enabled || st3.HasUpdate || st3.Ready || st3.Phase != "idle" || st3.LastCheck != 0 || st3.LastAttempt != 0 {
		t.Fatalf("损坏 state 应回落初始状态: %+v", st3)
	}
}

func TestUpdateActiveConnections(t *testing.T) {
	t.Run("HTTP长连接", func(t *testing.T) {
		s := portalNAS(t, t.TempDir())
		f := newUpdateFixture(t)
		streamGate := make(chan struct{})
		var streamOnce sync.Once
		unblock := func() { streamOnce.Do(func() { close(streamGate) }) }
		t.Cleanup(unblock)
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: begin\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-streamGate:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, "data: end\n\n")
		}))
		t.Cleanup(app.Close)
		provider, providerBase := portalClient(t, s, "1000", t.TempDir())
		accessor, accessorBase := portalClient(t, s, "1000", t.TempDir())
		verifier := release.NewVerifier(f.pub)
		provider.setUpdateStorageWith(t.TempDir(), f.src, verifier, "0.3.1", f.now)
		accessor.setUpdateStorageWith(t.TempDir(), f.src, verifier, "0.3.1", f.now)
		port := app.Listener.Addr().(*net.TCPAddr).Port
		operate(t, providerBase, fmt.Sprintf(`{"action":"forward-add","name":"流测试","target":"%d"}`, port), 200)
		time.Sleep(30 * time.Millisecond)
		rows := operate(t, accessorBase, `{"action":"forward-list"}`, 200).Forwards
		var row Forward
		found := false
		for _, r := range rows {
			if r.Online && !r.Local && r.URL != "" {
				row = r
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("未找到访问端转发行: %+v", rows)
		}
		client := &http.Client{Timeout: 10 * time.Second}
		res, err := client.Get(row.URL + "/stream")
		must(t, err)
		reader := bufio.NewReader(res.Body)
		line, err := reader.ReadString('\n')
		must(t, err)
		if line != "data: begin\n" {
			t.Fatalf("首行错误 %q", line)
		}
		waitActive(t, provider, true)
		waitActive(t, accessor, true)
		st := updateStatusOf(t, providerBase)
		if st.ActiveConnections <= 0 {
			t.Fatalf("update-status 未反映在途连接: %d", st.ActiveConnections)
		}
		unblock()
		_, err = io.ReadAll(reader)
		must(t, err)
		res.Body.Close()
		waitActive(t, provider, false)
		waitActive(t, accessor, false)
	})
	t.Run("TCP回显", func(t *testing.T) {
		s := portalNAS(t, t.TempDir())
		f := newUpdateFixture(t)
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		must(t, err)
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					_, _ = io.Copy(conn, conn)
				}(conn)
			}
		}()
		echoPort := ln.Addr().(*net.TCPAddr).Port
		provider, providerBase := portalClient(t, s, "1001", t.TempDir())
		guest, guestBase := portalClient(t, s, "1002", t.TempDir())
		verifier := release.NewVerifier(f.pub)
		provider.setUpdateStorageWith(t.TempDir(), f.src, verifier, "0.3.1", f.now)
		guest.setUpdateStorageWith(t.TempDir(), f.src, verifier, "0.3.1", f.now)
		operate(t, providerBase, fmt.Sprintf(`{"action":"forward-add","TCP":true,"Target":"%d:80"}`, echoPort), 200)
		rows := operate(t, providerBase, `{"action":"forward-list"}`, 200).Forwards
		var id string
		for _, r := range rows {
			if r.Local && r.TCP {
				id = r.ID
			}
		}
		if id == "" {
			t.Fatalf("未创建 TCP 转发: %+v", rows)
		}
		shareAction(t, s, "1001", "share", id, "#1002", 200)
		st := operate(t, guestBase, `{"action":"forward-list"}`, 200)
		var alias string
		for _, r := range st.Forwards {
			if r.TCP && r.Online {
				alias = r.ID
			}
		}
		if alias == "" {
			t.Fatalf("未收到共享 TCP: %+v", st.Forwards)
		}
		local := freePort(t)
		mapped := operate(t, guestBase, fmt.Sprintf(`{"action":"map-port","id":%q,"port":%d,"generation":%d}`, alias, local, st.Generation), 200)
		bound := false
		for _, r := range mapped.Forwards {
			if r.MappedPort == local && r.Bound {
				bound = true
			}
		}
		if !bound {
			t.Fatalf("映射未建立: %+v", mapped.Forwards)
		}
		conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", local), 3*time.Second)
		must(t, err)
		conn.SetDeadline(time.Now().Add(6 * time.Second))
		if _, err := conn.Write([]byte("ping")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4)
		if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
			t.Fatalf("回显失败: %v %q", err, buf)
		}
		waitActive(t, provider, true)
		waitActive(t, guest, true)
		conn.Close()
		waitActive(t, provider, false)
		waitActive(t, guest, false)
	})
}

func TestUpdateStableSwitchAndRestart(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.4.0", "0.3.0", "预发布", nil, func(r *release.Release, m *release.Manifest) { r.Prerelease = true })
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	settings := defaultUpdateSettings()
	settings.StableOnly = false
	setUpdateSettingsAction(t, base, settings)
	checkSettled(t, c, base)
	waitUpdate(t, c, "预发布包就绪", func(s *UpdateStatus) bool { return !s.Downloading && s.Ready })
	settings.StableOnly = true
	settings.AutoInstall = true
	setUpdateSettingsAction(t, base, settings)
	s := operate(t, base, `{"action":"update-prepare"}`, 200).Update
	if s.HasUpdate || s.Ready || s.StagedPath != "" {
		t.Error("切回稳定版后预发布仍可安装")
	}
	if checkSettled(t, c, base).HasUpdate {
		t.Fatal("仍推荐预发布")
	}
	c2, _, _ := updateTestClient(t, f, "0.3.1", dir)
	if s = c2.status().Update; s.HasUpdate || s.Ready {
		t.Error("重启后恢复了预发布包")
	}
}

func TestUpdateReadyMatchesSelection(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.3.2", "0.3.0", "旧候选", nil)
	c, base, _ := updateTestClient(t, f, "0.3.1", "")
	checkSettled(t, c, base)
	waitUpdate(t, c, "下载完成", func(s *UpdateStatus) bool { return !s.Downloading && s.Ready })
	settings := defaultUpdateSettings()
	settings.AutoDownload = false
	setUpdateSettingsAction(t, base, settings)
	f.addRelease("0.3.3", "0.3.0", "新候选", nil)
	if s := checkSettled(t, c, base); s.LatestVersion != "0.3.3" || s.Ready || s.StagedPath != "" || s.Downloaded != 0 {
		t.Fatal("旧包被当作新包就绪")
	}
	operate(t, base, `{"action":"update-download"}`, 200)
	waitUpdate(t, c, "下载新候选", func(s *UpdateStatus) bool {
		return s.Ready && strings.HasSuffix(s.StagedPath, release.FileName("0.3.3"))
	})
}

func TestUpdateSessionCompatibility(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.4.0", "0.4.0", "需要升级", nil)
	f.addRelease("0.3.2", "0.3.0", "兼容", nil)
	c, base, _ := updateTestClient(t, f, "0.3.1", "")
	c.setUpdateServer(http.Header{"X-Fngit-Version": {"0.4.0"}})
	checkSettled(t, c, base)
	waitUpdate(t, c, "新版就绪", func(s *UpdateStatus) bool { return s.Ready && s.LatestVersion == "0.4.0" })
	settings := defaultUpdateSettings()
	settings.AutoDownload = false
	setUpdateSettingsAction(t, base, settings)
	for _, h := range []http.Header{{"X-Fngit-Version": {"0.3.0"}}, nil, {"X-Fngit-Version": {"0.4.0", "0.4.0"}}} {
		c.setUpdateServer(h)
		s := operate(t, base, `{"action":"update-prepare"}`, 200).Update
		if s.LatestVersion != "0.3.2" || s.Requirement == "" || s.Ready || s.StagedPath != "" {
			t.Fatalf("切换飞牛后仍可使用不兼容包 %+v", s)
		}
	}
}

func TestUpdatePartialManifestRetry(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.3.2", "0.3.0", "旧版本", nil)
	f.addRelease("0.3.3", "0.3.0", "新版本", nil)
	key := release.Tag("0.3.3")
	sig := f.assets[key]["update.json.sig"]
	f.setServedAsset("0.3.3", "update.json.sig", nil)
	c, base, _ := updateTestClient(t, f, "0.3.1", "")
	settings := defaultUpdateSettings()
	settings.AutoDownload = false
	setUpdateSettingsAction(t, base, settings)
	if s := checkSettled(t, c, base); s.LatestVersion != "0.3.2" {
		t.Fatal("坏清单未跳过")
	}
	f.setServedAsset("0.3.3", "update.json.sig", sig)
	if s := checkSettled(t, c, base); s.LatestVersion != "0.3.3" {
		t.Fatal("相同列表中的清单没有重试")
	}
}

func TestUpdateStagedCleanup(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, updateStagedRoot, "0.3.1")
	must(t, os.MkdirAll(root, 0700))
	name := release.FileName("0.3.1")
	old := time.Now().Add(-8 * 24 * time.Hour)
	for _, file := range []string{name, name + ".part-1", "other.txt", "update.json.sig"} {
		path := filepath.Join(root, file)
		must(t, os.WriteFile(path, []byte("sample"), 0600))
		if file != "update.json.sig" {
			must(t, os.Chtimes(path, old, old))
		}
	}
	updateTestClient(t, newUpdateFixture(t), "0.3.2", dir)
	for _, file := range []string{name, name + ".part-1", "other.txt", "update.json.sig"} {
		_, e := os.Stat(filepath.Join(root, file))
		if os.IsNotExist(e) != strings.HasPrefix(file, name) {
			t.Fatalf("错误清理 %s", file)
		}
	}
}

func TestUpdateHandoff(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.3.2", "0.3.0", "交接测试", nil)
	c, base, _ := updateTestClient(t, f, "0.3.1", "")
	checkSettled(t, c, base)
	s := waitUpdate(t, c, "已就绪", func(s *UpdateStatus) bool { return s.Ready && !s.Downloading })
	req := installRequest{Generation: c.status().Generation, Version: s.LatestVersion, SHA256: s.SHA256}
	reserve := func(r installRequest, code int) *UpdateStatus {
		b, err := json.Marshal(r)
		must(t, err)
		return operate(t, base, `{"action":"update-handoff","Install":`+string(b)+"}", code).Update
	}
	for _, change := range []func(*installRequest){
		func(r *installRequest) { r.Generation++ }, func(r *installRequest) { r.Version = "0.3.3" },
		func(r *installRequest) { r.SHA256 = "" }, func(r *installRequest) { r.Automatic = true },
	} {
		other := req
		change(&other)
		reserve(other, 409)
	}
	operate(t, base, `{"action":"update-prepare"}`, 200)
	done := c.enterActive()
	if st := reserve(req, 200); st.Handoff || st.ActiveConnections != 1 {
		t.Fatal("准备期间进入的连接未获保护")
	}
	other := c.enterActive()
	if other == nil {
		t.Fatal("等待空闲时不应阻断连接")
	}
	other()
	done()
	if !reserve(req, 200).Handoff || c.enterActive() != nil {
		t.Fatal("未保护交接窗口")
	}
	reserve(req, 409)
	operate(t, base, `{"action":"update-resume"}`, 200)
	done = c.enterActive()
	if done == nil {
		t.Fatal("交接取消后仍拒绝新连接")
	}
	req.Force = true
	if !reserve(req, 200).Handoff {
		t.Fatal("明确允许中断后应能交接")
	}
	done()
	c.activityMu.Lock()
	c.handoffUntil = time.Now().Add(-time.Second)
	c.activityMu.Unlock()
	if done = c.enterActive(); done == nil {
		t.Fatal("交接超时未恢复")
	} else {
		done()
	}
}

func TestUpdateReconnectReusesCompatibleSignedFile(t *testing.T) {
	f := newUpdateFixture(t)
	f.addRelease("0.4.1", "0.4.0", "仅新飞牛可用", nil)
	c, base, dir := updateTestClient(t, f, "0.3.1", "")
	h := http.Header{"X-Fngit-Version": {"0.4.0"}}
	c.setUpdateServer(h)
	checkSettled(t, c, base)
	waitUpdate(t, c, "就绪", func(s *UpdateStatus) bool { return s.Ready && !s.Downloading })
	settings := defaultUpdateSettings()
	settings.AutoDownload = false
	setUpdateSettingsAction(t, base, settings)
	calls := f.assetCalls.Load()
	f.setAssetFailure(release.FileName("0.4.1"), 503)
	restarted, url, _ := updateTestClient(t, f, "0.3.1", dir)
	if s := restarted.status().Update; s.Ready || s.HasUpdate {
		t.Fatal("未确认飞牛版本前不应安装")
	}
	restarted.setUpdateServer(h)
	operate(t, url, `{"action":"update-download"}`, 200)
	s := waitUpdate(t, restarted, "重新验签", func(s *UpdateStatus) bool { return !s.Downloading })
	if !s.Ready || f.assetCalls.Load() != calls {
		t.Fatal("已有可用签名包，重连后却依赖外部下载")
	}
}

func TestUpdateLegacySettingsKeepProtection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	must(t, os.WriteFile(path, []byte(`{"AutoDownload":false,"RollbackOnFailure":false}`), 0600))
	s := loadUpdateSettings(path)
	if s.AutoDownload || !s.StableOnly || !s.DelayOnActive || s.AutoInstall {
		t.Fatal("旧版未填写的选项丢失了保护默认值")
	}
}
