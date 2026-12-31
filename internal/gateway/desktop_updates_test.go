package gateway

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fngitlink/internal/link"
	rel "fngitlink/internal/release"
)

func peBytes(tag string) []byte { return peBytesSize(tag, 512) }

func peBytesSize(tag string, size int) []byte {
	if size < 256 {
		size = 256
	}
	data := make([]byte, size)
	data[0], data[1] = 'M', 'Z'
	data[0x3c] = 64
	copy(data[64:], []byte{'P', 'E', 0, 0})
	data[68], data[69] = 0x64, 0x86
	copy(data[128:], tag)
	return data
}

type desktopFixture struct {
	t      *testing.T
	mu     sync.Mutex
	root   string
	bin    string
	srv    *httptest.Server
	src    *rel.Source
	priv   ed25519.PrivateKey
	verify rel.Verifier
	rels   []rel.Release
	assets map[string][]byte
	badExe map[string]bool
	calls  int
	block  chan struct{}
	status int
	retry  string
	etag   string
}

func newDesktopFixture(t *testing.T) *desktopFixture {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &desktopFixture{t: t, root: t.TempDir(), bin: t.TempDir(), priv: priv, verify: rel.NewVerifier(pub), assets: map[string][]byte{}, badExe: map[string]bool{}}
	if err := os.WriteFile(filepath.Join(f.bin, "FnGateway.exe"), peBytes("builtin"), 0600); err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	src := rel.DefaultSource()
	src.APIBase, src.DownloadBase = f.srv.URL, f.srv.URL
	src.AllowHTTP = true
	src.AllowedHosts["127.0.0.1"] = true
	f.src = src
	return f
}

func (f *desktopFixture) addAssetLocked(version, name string, data []byte) rel.Asset {
	url := f.src.AssetURL(version, name)
	f.assets[rel.Tag(version)+"/"+name] = data
	return rel.Asset{Name: name, Size: int64(len(data)), BrowserDownloadURL: url}
}

func (f *desktopFixture) publish(version, minFnOS, notes string, exe []byte, mod ...func(*rel.Release)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := rel.Manifest{Product: rel.Product, Platform: rel.Platform, Version: version, MinFnOS: minFnOS, FileName: rel.FileName(version), Size: int64(len(exe)), SHA256: rel.Digest(exe), Notes: notes}
	raw, _ := json.MarshalIndent(m, "", "  ")
	raw = append(raw, '\n')
	sig, err := rel.SignManifest(f.priv, raw)
	if err != nil {
		f.t.Fatal(err)
	}
	r := rel.Release{TagName: rel.Tag(version), PublishedAt: "2026-12-30T00:00:00Z"}
	r.Assets = []rel.Asset{f.addAssetLocked(version, "update.json", raw), f.addAssetLocked(version, "update.json.sig", []byte(sig)), f.addAssetLocked(version, rel.FileName(version), exe)}
	for _, fn := range mod {
		fn(&r)
	}
	f.rels = append([]rel.Release{r}, f.rels...)
}

func (f *desktopFixture) noise(tagName string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rels = append([]rel.Release{{TagName: tagName}}, f.rels...)
}

func (f *desktopFixture) set(fn func(*desktopFixture)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *desktopFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if strings.HasPrefix(r.URL.Path, "/repos/"+rel.Repository+"/releases") {
		f.calls++
		block := f.block
		f.mu.Unlock()
		if block != nil {
			select {
			case <-block:
			case <-r.Context().Done():
				return
			}
		}
		f.mu.Lock()
		status, retry, etag := f.status, f.retry, f.etag
		items := append([]rel.Release(nil), f.rels...)
		f.mu.Unlock()
		if status != 0 {
			if retry != "" {
				w.Header().Set("Retry-After", retry)
			}
			w.WriteHeader(status)
			return
		}
		if etag != "" && r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		_ = json.NewEncoder(w).Encode(items)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"+rel.Repository+"/releases/download/"), "/")
	if len(parts) == 2 {
		key := parts[0] + "/" + parts[1]
		if data, ok := f.assets[key]; ok {
			if f.badExe[key] {
				bad := append([]byte(nil), data...)
				if len(bad) > 128 {
					bad[128] ^= 0xff
				}
				data = bad
			}
			f.mu.Unlock()
			w.Write(data)
			return
		}
	}
	f.mu.Unlock()
	http.NotFound(w, r)
}

func (f *desktopFixture) gateway(serverVersion, builtinVersion string) *Gateway {
	f.t.Helper()
	g := newUnifiedWith(f.root, "#1000", f.src, &f.verify)
	g.SetServerRelease(serverVersion)
	if err := g.LoadHelpers(f.bin, builtinVersion); err != nil {
		f.t.Fatal(err)
	}
	return g
}

func desktopCall(t *testing.T, g *Gateway, method, path, admin, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, link.GatewayBase+path, reader)
	req.Header.Set("X-Trim-Userid", "1000")
	if admin != "" {
		req.Header.Set("X-Trim-Isadmin", admin)
	}
	if method == http.MethodPost {
		req.Header.Set("Origin", "https://test.invalid")
		req.Header.Set("X-FnGit-Origin", "https://test.invalid")
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	return w
}

func desktopStatus(t *testing.T, g *Gateway, admin string) desktopStatusView {
	t.Helper()
	w := desktopCall(t, g, http.MethodGet, "/v1/desktop", admin, "")
	if w.Code != 200 {
		t.Fatalf("desktop status %d %s", w.Code, w.Body.String())
	}
	var v desktopStatusView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func waitDesktop(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待超时: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func checkAndWait(t *testing.T, g *Gateway) {
	t.Helper()
	start := time.Now()
	w := desktopCall(t, g, http.MethodPost, "/v1/desktop/check", "true", "{}")
	if w.Code != 200 {
		t.Fatalf("check %d %s", w.Code, w.Body.String())
	}
	waitDesktop(t, func() bool {
		g.desktop.mu.Lock()
		defer g.desktop.mu.Unlock()
		return !g.desktop.checking
	}, "检查完成")
	_ = start
}

func waitIdleDownloads(t *testing.T, g *Gateway) {
	t.Helper()
	waitDesktop(t, func() bool {
		g.desktop.mu.Lock()
		defer g.desktop.mu.Unlock()
		return !g.desktop.checking && !g.desktop.downloading
	}, "下载完成")
}

func TestDesktopUpdatesDiscoveryCompatibilityAndVersions(t *testing.T) {
	f := newDesktopFixture(t)
	f.noise("v0.4.4-3")
	f.noise("gateway-fnos-v0.3.1")
	f.publish("0.3.1-2", "0.3.0", "修复菜单定位", peBytes("031-2"))
	f.publish("0.3.1-10", "0.3.0", "优化连接列表刷新\n提高连接稳定性", peBytes("031-10"))
	f.publish("0.4.0", "0.4.0", "需要新版飞牛", peBytes("040"))
	f.publish("0.9.0", "0.3.0", "草稿", peBytes("090"), func(r *rel.Release) { r.Draft = true })
	f.publish("0.8.0", "0.3.0", "预发布", peBytes("080"), func(r *rel.Release) { r.Prerelease = true })
	f.publish("0.7.0", "0.3.0", "坏签名", peBytes("070"))
	f.set(func(fx *desktopFixture) {
		key := rel.Tag("0.7.0") + "/update.json"
		fx.assets[key] = append([]byte(" "), fx.assets[key]...)
	})
	g := f.gateway("0.3.1", "0.3.0-2")
	// 初始：仅内置包，推荐与旧下载入口都指向内置客户端；界面版版本仍是飞牛 0.3.1。
	st := desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.0-2" || st.Recommended.Source != "builtin" || st.ServerVersion != "0.3.1" || st.BuiltinVersion != "0.3.0-2" {
		t.Fatalf("初始状态错误: %+v", st.Recommended)
	}
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	st = desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.1-10" || st.Recommended.Source != "cache" || !st.Recommended.Cached {
		t.Fatalf("应选择最高兼容版本 0.3.1-10，实际 %+v", st.Recommended)
	}
	if st.Recommended.SHA256 != rel.Digest(peBytes("031-10")) || st.Recommended.Size != int64(len(peBytes("031-10"))) {
		t.Fatal("推荐版本摘要或大小不匹配")
	}
	if st.Recommended.Notes != "优化连接列表刷新\n提高连接稳定性" || st.Recommended.MinFnOS != "0.3.0" {
		t.Fatalf("推荐版本说明或兼容信息不正确: %+v", st.Recommended)
	}
	if st.LatestVersion != "0.4.0" || st.LatestCompatible || !strings.Contains(st.Requirement, "0.4.0") {
		t.Fatalf("不兼容最新版提示不正确: %+v", st)
	}
	if st.UpdateAvailable {
		t.Fatal("已缓存后不应再显示待更新")
	}
	if len(st.History) != 2 || st.History[0].Version != "0.3.1-10" || st.History[1].Version != "0.3.0-2" || !st.History[1].Builtin {
		t.Fatalf("历史版本不正确: %+v", st.History)
	}
	// 飞牛界面与诊断版本不被客户端版本影响。
	pw := desktopCall(t, g, http.MethodGet, "/v1/ports", "true", "")
	var dash portDashboard
	if pw.Code != 200 || json.Unmarshal(pw.Body.Bytes(), &dash) != nil || dash.Version != "0.3.1" {
		t.Fatalf("飞牛界面版本应保持 0.3.1: %s", pw.Body.String())
	}
	if g.releaseVersion() != "0.3.1" {
		t.Fatal("网关诊断版本应为飞牛端版本")
	}
	// 旧 /v1/helpers 形状仍兼容，下载名与内容为新推荐版本。
	iw := desktopCall(t, g, http.MethodGet, "/v1/helpers", "true", "")
	var idx downloads
	if iw.Code != 200 || json.Unmarshal(iw.Body.Bytes(), &idx) != nil || idx.Version != "0.3.1-10" || len(idx.Packages) != 1 || idx.Packages[0].Name != rel.FileName("0.3.1-10") {
		t.Fatalf("下载索引错误: %s", iw.Body.String())
	}
	dw := desktopCall(t, g, http.MethodGet, "/v1/helpers/"+idx.Packages[0].Name, "", "")
	if dw.Code != 200 || string(dw.Body.Bytes()) != string(peBytes("031-10")) {
		t.Fatalf("下载内容错误 %d", dw.Code)
	}
	if dw.Header().Get("ETag") != "\""+rel.Digest(peBytes("031-10"))+"\"" {
		t.Fatalf("ETag 不正确: %q", dw.Header().Get("ETag"))
	}
	req := httptest.NewRequest(http.MethodGet, link.GatewayBase+"/v1/helpers/"+idx.Packages[0].Name, nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("Range", "bytes=0-63")
	rr := httptest.NewRecorder()
	g.ServeHTTP(rr, req)
	if rr.Code != http.StatusPartialContent || len(rr.Body.Bytes()) != 64 {
		t.Fatalf("Range 下载失败: %d", rr.Code)
	}
}

func TestDesktopUpdatesRetentionOfflineRestartAndFallback(t *testing.T) {
	f := newDesktopFixture(t)
	g := f.gateway("0.3.1", "0.3.0-2")
	f.publish("0.3.1-2", "0.3.0", "v2", peBytes("031-2"))
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	if got := desktopStatus(t, g, "true").Recommended.Version; got != "0.3.1-2" {
		t.Fatalf("rec=%s", got)
	}
	f.publish("0.3.1-3", "0.3.0", "v3", peBytes("031-3"))
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	f.publish("0.3.1-4", "0.3.0", "v4", peBytes("031-4"))
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	st := desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.1-4" {
		t.Fatalf("rec=%s", st.Recommended.Version)
	}
	if len(st.History) != 3 || st.History[0].Version != "0.3.1-4" || st.History[1].Version != "0.3.1-3" || st.History[2].Version != "0.3.0-2" {
		t.Fatalf("应仅保留最近两个缓存和内置包: %+v", st.History)
	}
	if _, err := os.Stat(filepath.Join(f.root, desktopDirName, "versions", "0.3.1-2")); !os.IsNotExist(err) {
		t.Fatal("超出保留数量的旧缓存应被清理")
	}
	if w := desktopCall(t, g, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-2"), "true", ""); w.Code != 404 {
		t.Fatalf("已清理版本应返回 404，实际 %d", w.Code)
	}
	// 历史版本仍可从飞牛本地下载。
	if w := desktopCall(t, g, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-3"), "true", ""); w.Code != 200 || string(w.Body.Bytes()) != string(peBytes("031-3")) {
		t.Fatalf("历史版本下载失败: %d", w.Code)
	}
	// 断网重启：缓存仍可用。
	f.set(func(fx *desktopFixture) { fx.status = http.StatusBadGateway })
	g2 := f.gateway("0.3.1", "0.3.0-2")
	st = desktopStatus(t, g2, "true")
	if st.Recommended.Version != "0.3.1-4" || len(st.History) != 3 {
		t.Fatalf("重启后应保留已验证缓存: %+v", st)
	}
	checkAndWait(t, g2)
	st = desktopStatus(t, g2, "true")
	if st.Recommended.Version != "0.3.1-4" || st.LastError == "" {
		t.Fatalf("离线检查失败时应保留可用包并提示错误: %+v", st)
	}
	if w := desktopCall(t, g2, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-4"), "true", ""); w.Code != 200 || string(w.Body.Bytes()) != string(peBytes("031-4")) {
		t.Fatal("离线时缓存下载应继续可用")
	}
	if w := desktopCall(t, g2, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.0-2"), "true", ""); w.Code != 200 {
		t.Fatal("内置包应始终可下载")
	}
	// 重启时重新核对缓存：破坏最新的安装包后应自动回退到上一个有效缓存。
	corrupt := filepath.Join(f.root, desktopDirName, "versions", "0.3.1-4", rel.FileName("0.3.1-4"))
	if err := os.WriteFile(corrupt, peBytes("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	f.set(func(fx *desktopFixture) { fx.status = 0 })
	g3 := f.gateway("0.3.1", "0.3.0-2")
	st = desktopStatus(t, g3, "true")
	if st.Recommended.Version != "0.3.1-3" || st.Recommended.Source != "cache" {
		t.Fatalf("损坏的最新缓存应回退到上一缓存: %+v", st.Recommended)
	}
	if _, err := os.Stat(filepath.Join(f.root, desktopDirName, "versions", "0.3.1-4")); !os.IsNotExist(err) {
		t.Fatal("损坏缓存应被移除")
	}
	if w := desktopCall(t, g3, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-3"), "true", ""); w.Code != 200 {
		t.Fatal("回退后的缓存应可下载")
	}
}

func TestDesktopUpdatesSettingsManualCacheAndPermissions(t *testing.T) {
	f := newDesktopFixture(t)
	f.publish("0.3.1-2", "0.3.0", "新版本", peBytes("031-2"))
	g := f.gateway("0.3.1", "0.3.0-2")
	// 非管理账号不能修改设置、触发检查或缓存；但可查看状态和下载。
	if w := desktopCall(t, g, http.MethodPost, "/v1/desktop/settings", "false", "{\"AutoDownload\":false}"); w.Code != 403 {
		t.Fatalf("普通账号修改设置应 403，实际 %d", w.Code)
	}
	if w := desktopCall(t, g, http.MethodPost, "/v1/desktop/check", "false", "{}"); w.Code != 403 {
		t.Fatalf("普通账号触发检查应 403，实际 %d", w.Code)
	}
	if w := desktopCall(t, g, http.MethodPost, "/v1/desktop/download", "false", "{\"Version\":\"0.3.1-2\"}"); w.Code != 403 {
		t.Fatalf("普通账号缓存应 403，实际 %d", w.Code)
	}
	if w := desktopCall(t, g, http.MethodPost, "/v1/desktop/settings", "true", "{\"Unknown\":true}"); w.Code != 400 {
		t.Fatalf("未知字段应 400，实际 %d", w.Code)
	}
	// 缺少跨站来源保护应被拒绝。
	req := httptest.NewRequest(http.MethodPost, link.GatewayBase+"/v1/desktop/settings", strings.NewReader("{\"AutoDownload\":false}"))
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "true")
	req.Header.Set("Content-Type", "application/json")
	ww := httptest.NewRecorder()
	g.ServeHTTP(ww, req)
	if ww.Code != 403 {
		t.Fatalf("缺少来源头应 403，实际 %d", ww.Code)
	}
	w := desktopCall(t, g, http.MethodPost, "/v1/desktop/settings", "true", "{\"AutoDownload\":false}")
	if w.Code != 200 {
		t.Fatalf("保存设置失败: %d %s", w.Code, w.Body.String())
	}
	var st desktopStatusView
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.AutoDownload || !st.AutoCheck {
		t.Fatalf("设置未生效: %+v", st)
	}
	// 自动下载关闭：检查只发现版本，不缓存，也不替换推荐下载。
	checkAndWait(t, g)
	time.Sleep(50 * time.Millisecond)
	g.desktop.mu.Lock()
	downloading := g.desktop.downloading
	g.desktop.mu.Unlock()
	if downloading {
		t.Fatal("关闭自动下载后不应开始下载")
	}
	st = desktopStatus(t, g, "true")
	if !st.UpdateAvailable || st.PendingVersion != "0.3.1-2" || st.Recommended.Version != "0.3.0-2" || st.LatestVersion != "0.3.1-2" || !st.LatestCompatible {
		t.Fatalf("待缓存状态不正确: %+v", st)
	}
	if st.LastError != "" {
		t.Fatalf("刚设置完成后检查不应报错: %q", st.LastError)
	}
	iw := desktopCall(t, g, http.MethodGet, "/v1/helpers", "true", "")
	var idx downloads
	if json.Unmarshal(iw.Body.Bytes(), &idx) != nil || idx.Version != "0.3.0-2" {
		t.Fatal("缓存前下载页应继续使用内置包")
	}
	// 管理账号手动缓存到飞牛后切换推荐版本。
	if w := desktopCall(t, g, http.MethodPost, "/v1/desktop/download", "true", "{\"Version\":\"0.3.1-2\"}"); w.Code != 200 {
		t.Fatalf("手动缓存失败 %d %s", w.Code, w.Body.String())
	}
	waitIdleDownloads(t, g)
	st = desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.1-2" || st.UpdateAvailable || st.PendingVersion != "" {
		t.Fatalf("手动缓存后应切换推荐: %+v", st)
	}
	// 普通用户可读状态但不能改设置；下载端点保持登录保护。
	noAuth := httptest.NewRequest(http.MethodGet, link.GatewayBase+"/v1/desktop", nil)
	noAuthW := httptest.NewRecorder()
	g.ServeHTTP(noAuthW, noAuth)
	if noAuthW.Code != 401 {
		t.Fatalf("未登录应 401，实际 %d", noAuthW.Code)
	}
	us := desktopStatus(t, g, "false")
	if us.Admin {
		t.Fatal("普通用户 Admin 应为 false")
	}
	if w := desktopCall(t, g, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-2"), "false", ""); w.Code != 200 {
		t.Fatal("普通登录用户应可下载")
	}
	// 设置持久化：重启后仍关闭自动下载。
	g2 := f.gateway("0.3.1", "0.3.0-2")
	if st := desktopStatus(t, g2, "true"); st.AutoDownload || st.Recommended.Version != "0.3.1-2" {
		t.Fatalf("设置或缓存未持久化: %+v", st)
	}
}

func TestDesktopUpdatesDownloadFailureRateLimitAndRetry(t *testing.T) {
	f := newDesktopFixture(t)
	f.publish("0.3.1-2", "0.3.0", "新版本", peBytes("031-2"))
	f.set(func(fx *desktopFixture) { fx.badExe[rel.Tag("0.3.1-2")+"/"+rel.FileName("0.3.1-2")] = true })
	g := f.gateway("0.3.1", "0.3.0-2")
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	st := desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.0-2" || st.Recommended.Source != "builtin" {
		t.Fatalf("下载校验失败时推荐应保持内置包: %+v", st.Recommended)
	}
	if st.LastError == "" || !strings.Contains(st.LastError, "失败") {
		t.Fatalf("应提示下载或校验失败: %q", st.LastError)
	}
	if !st.UpdateAvailable || st.PendingVersion != "0.3.1-2" {
		t.Fatalf("失败后应保留可重试的新版本信息: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(f.root, desktopDirName, "versions", "0.3.1-2")); !os.IsNotExist(err) {
		t.Fatal("校验失败的缓存不应提交")
	}
	if w := desktopCall(t, g, http.MethodGet, "/v1/helpers", "true", ""); w.Code != 200 {
		t.Fatal("下载失败时内置包应仍可下载")
	}
	// 修复发布附件后，再次检查可自动重试并缓存成功。
	f.set(func(fx *desktopFixture) {
		delete(fx.badExe, rel.Tag("0.3.1-2")+"/"+rel.FileName("0.3.1-2"))
		fx.etag = "\"etag-1\""
	})
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	st = desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.1-2" || st.LastError != "" {
		t.Fatalf("重试后应成功: %+v", st)
	}
	// ETag 条件请求：第二次检查返回 304，不应产生错误且保留推荐。
	beforeCalls := 0
	f.mu.Lock()
	beforeCalls = f.calls
	f.mu.Unlock()
	checkAndWait(t, g)
	f.mu.Lock()
	afterCalls := f.calls
	f.mu.Unlock()
	if afterCalls <= beforeCalls {
		t.Fatal("条件请求没有被发送")
	}
	st = desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.1-2" || st.LastError != "" {
		t.Fatalf("304 后状态异常: %+v", st)
	}
	// 限流：保持现有可用包并提示稍后重试。
	f.set(func(fx *desktopFixture) { fx.status = http.StatusTooManyRequests; fx.retry = "2" })
	checkAndWait(t, g)
	st = desktopStatus(t, g, "true")
	if !strings.Contains(st.LastError, "受限") || st.Recommended.Version != "0.3.1-2" {
		t.Fatalf("限流处理异常: %+v", st)
	}
	if w := desktopCall(t, g, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-2"), "true", ""); w.Code != 200 {
		t.Fatal("限流时缓存应仍可下载")
	}
}

func TestDesktopUpdatesConcurrentChecksAndLoopBackoff(t *testing.T) {
	// 并发触发合并为一次 GitHub 请求。
	f := newDesktopFixture(t)
	g := f.gateway("0.3.1", "0.3.0-2")
	block := make(chan struct{})
	f.set(func(fx *desktopFixture) { fx.block = block })
	done := make(chan struct{}, 6)
	for i := 0; i < 6; i++ {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			g.desktop.Check(ctx)
			done <- struct{}{}
		}()
	}
	waitDesktop(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.calls == 1
	}, "首次请求发出")
	select {
	case <-done:
		t.Fatal("检查未完成前不应有调用返回")
	case <-time.After(60 * time.Millisecond):
	}
	close(block)
	for i := 0; i < 6; i++ {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("检查等待超时")
		}
	}
	f.mu.Lock()
	if f.calls != 1 {
		f.mu.Unlock()
		t.Fatalf("并发触发应合并为一次请求，实际 %d 次", f.calls)
	}
	f.mu.Unlock()

	// 后台循环：启动检查、失败退避重试、成功后按间隔检查、取消后停止。
	f2 := newDesktopFixture(t)
	f2.set(func(fx *desktopFixture) { fx.status = http.StatusBadGateway })
	g2 := f2.gateway("0.3.1", "0.3.0-2")
	g2.desktop.mu.Lock()
	g2.desktop.interval = 60 * time.Millisecond
	g2.desktop.retryBase = 15 * time.Millisecond
	g2.desktop.retryMax = 30 * time.Millisecond
	g2.desktop.mu.Unlock()
	f2.publish("0.3.1-2", "0.3.0", "新版本", peBytes("031-2"))
	ctx, cancel := context.WithCancel(context.Background())
	loopDone := make(chan struct{})
	go func() { g2.DesktopUpdateLoop(ctx); close(loopDone) }()
	waitDesktop(t, func() bool {
		f2.mu.Lock()
		defer f2.mu.Unlock()
		return f2.calls >= 3
	}, "失败后自动退避重试")
	f2.set(func(fx *desktopFixture) { fx.status = 0 })
	waitDesktop(t, func() bool {
		return desktopStatus(t, g2, "true").Recommended.Version == "0.3.1-2"
	}, "恢复后自动缓存新版本")
	cancel()
	select {
	case <-loopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("取消后后台循环应及时退出")
	}
	// 关停后不再发起检查。
	time.Sleep(30 * time.Millisecond)
	f2.mu.Lock()
	c1 := f2.calls
	f2.mu.Unlock()
	time.Sleep(120 * time.Millisecond)
	f2.mu.Lock()
	c2 := f2.calls
	f2.mu.Unlock()
	if c2 > c1 {
		t.Fatalf("循环退出后仍发起检查: %d -> %d", c1, c2)
	}
}

func TestDesktopUpdatesRuntimeCorruptionAndInUseRetention(t *testing.T) {
	f := newDesktopFixture(t)
	// 大文件便于保持下载连接占用，验证清理跳过正在提供的旧缓存。
	oldExe := peBytesSize("031-2", 6<<20)
	f.publish("0.3.1-2", "0.3.0", "v2", oldExe)
	g := f.gateway("0.3.1", "0.3.0-2")
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	f.publish("0.3.1-3", "0.3.0", "v3", peBytes("031-3"))
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	if v := desktopStatus(t, g, "true").Recommended.Version; v != "0.3.1-3" {
		t.Fatalf("rec=%s", v)
	}
	// 用真实 HTTP 响应拉取旧版本并暂时不读完，使其处于使用中。
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Trim-Userid", "1000")
		g.ServeHTTP(w, r)
	}))
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+link.GatewayBase+"/v1/helpers/"+rel.FileName("0.3.1-2"), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("打开旧版本下载失败 %v", err)
	}
	head := make([]byte, 64)
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatal(err)
	}
	waitDesktop(t, func() bool {
		g.desktop.mu.Lock()
		defer g.desktop.mu.Unlock()
		return g.desktop.inUse["0.3.1-2"] > 0
	}, "旧版本处于下载中")
	// 新版本到来触发清理旧缓存：正在下载的旧版本必须保留到下载结束。
	f.publish("0.3.1-4", "0.3.0", "v4", peBytes("031-4"))
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	if v := desktopStatus(t, g, "true").Recommended.Version; v != "0.3.1-4" {
		t.Fatalf("rec=%s", v)
	}
	if _, err := os.Stat(filepath.Join(f.root, desktopDirName, "versions", "0.3.1-2", rel.FileName("0.3.1-2"))); err != nil {
		t.Fatal("下载中的旧缓存不应被清理:", err)
	}
	rest, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || len(head)+len(rest) != len(oldExe) {
		t.Fatalf("下载中被清理影响导致内容不完整: %v len=%d", err, len(head)+len(rest))
	}
	waitDesktop(t, func() bool {
		_, err := os.Stat(filepath.Join(f.root, desktopDirName, "versions", "0.3.1-2"))
		return os.IsNotExist(err)
	}, "下载结束后清理旧缓存")
	st := desktopStatus(t, g, "true")
	if len(st.History) != 3 || st.History[0].Version != "0.3.1-4" || st.History[1].Version != "0.3.1-3" || st.History[2].Version != "0.3.0-2" {
		t.Fatalf("清理后历史不正确: %+v", st.History)
	}
	// 运行期间缓存文件被替换：检测到变化后隔离该版本并回退到有效缓存。
	corrupt := filepath.Join(f.root, desktopDirName, "versions", "0.3.1-4", rel.FileName("0.3.1-4"))
	if err := os.WriteFile(corrupt, append(peBytes("x"), 0, 0), 0600); err != nil {
		t.Fatal(err)
	}
	if w := desktopCall(t, g, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-4"), "true", ""); w.Code != 503 {
		t.Fatalf("被替换的缓存文件应拒绝提供，实际 %d", w.Code)
	}
	st = desktopStatus(t, g, "true")
	if st.Recommended.Version != "0.3.1-3" {
		t.Fatalf("损坏后应回退到有效缓存: %+v", st.Recommended)
	}
	if w := desktopCall(t, g, http.MethodGet, "/v1/helpers/"+rel.FileName("0.3.1-3"), "true", ""); w.Code != 200 {
		t.Fatal("回退后的缓存应可下载")
	}
	// 归档到内置包：删除全部缓存后仍可下载内置客户端。
	f.set(func(fx *desktopFixture) {
		fx.rels = nil
	})
	g2 := f.gateway("0.3.1", "0.3.0-2")
	_ = os.RemoveAll(filepath.Join(f.root, desktopDirName, "versions"))
	g3 := f.gateway("0.3.1", "0.3.0-2")
	st = desktopStatus(t, g3, "true")
	if st.Recommended.Source != "builtin" || st.Recommended.Version != "0.3.0-2" {
		t.Fatalf("无缓存时应回退内置包: %+v", st.Recommended)
	}
	_ = g2
	_ = fmt.Sprint
	_ = link.GatewayBase
}

func TestDesktopUpdatesRetryPartialList(t *testing.T) {
	f := newDesktopFixture(t)
	f.publish("0.3.2", "0.3.0", "新版本", peBytes("032"))
	g := f.gateway("0.3.1", "0.3.1")
	key := rel.Tag("0.3.2") + "/update.json"
	var saved []byte
	f.set(func(fx *desktopFixture) { fx.etag = "rev1"; saved = fx.assets[key]; delete(fx.assets, key) })
	g.desktop.Check(t.Context())
	waitIdleDownloads(t, g)
	if desktopStatus(t, g, "true").LastError == "" {
		t.Fatal("未报告临时错误")
	}
	f.set(func(fx *desktopFixture) { fx.assets[key] = saved })
	g.desktop.Check(t.Context())
	waitIdleDownloads(t, g)
	if s := desktopStatus(t, g, "true"); s.Recommended.Version != "0.3.2" || s.LastError != "" {
		t.Errorf("列表未变时仍应重试清单，实际 %s %s", s.Recommended.Version, s.LastError)
	}
}

func TestDesktopUpdatesOlderCompatible(t *testing.T) {
	f := newDesktopFixture(t)
	f.publish("0.3.2", "0.3.0", "可用", peBytes("032"))
	for i := 0; i < 12; i++ {
		f.publish(fmt.Sprintf("0.4.%d", i), "0.4.0", "需升级飞牛", peBytes("04"))
	}
	g := f.gateway("0.3.1", "0.3.1")
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	if s := desktopStatus(t, g, "true"); s.Recommended.Version != "0.3.2" || s.LatestVersion != "0.4.11" {
		t.Errorf("应从第 13 个发布取得兼容包并提示最新版本，实际 %s %s", s.Recommended.Version, s.LatestVersion)
	}
}

func TestDesktopUpdatesBuiltinReleaseLink(t *testing.T) {
	f := newDesktopFixture(t)
	f.publish("0.3.1", "0.3.0", "首版", peBytes("builtin"))
	g := f.gateway("0.3.1", "0.3.1")
	checkAndWait(t, g)
	waitIdleDownloads(t, g)
	s := desktopStatus(t, g, "true")
	if !s.Recommended.Builtin || s.Recommended.Cached || s.Recommended.GitHubURL != f.src.AssetURL("0.3.1", rel.FileName("0.3.1")) || s.Recommended.Notes != "首版" || s.PendingVersion != "" {
		t.Fatal("同版本同摘要未合并直连信息")
	}
	f.publish("0.3.1", "0.3.0", "不匹配", peBytes("other"))
	checkAndWait(t, g)
	if s := desktopStatus(t, g, "true"); s.Recommended.GitHubURL != "" {
		t.Fatal("同版本不同摘要不应提供直连")
	}
}

func TestDesktopUpdatesRejectInvalidDownload(t *testing.T) {
	f := newDesktopFixture(t)
	g := f.gateway("0.3.1", "0.3.1")
	g.desktop.settings.AutoDownload = false
	f.publish("0.3.2", "0.3.0", "新版", peBytes("032"))
	checkAndWait(t, g)
	for _, body := range []string{"", "null", `{"Versio":"0.3.1"}`, `{}{}`, `{"Version":42}`, `{"Version":null}`, `{"Version":"0.3.2","Version":"0.3.2"}`, `{}bad`} {
		w := desktopCall(t, g, "POST", "/v1/desktop/download", "true", body)
		if w.Code != 400 {
			t.Errorf("错误请求 %q 未被拒绝，状态码 %d", body, w.Code)
		}
	}
	waitIdleDownloads(t, g)
	if desktopStatus(t, g, "true").Recommended.Version != "0.3.1" {
		t.Fatal("无效请求触发了缓存")
	}
}
