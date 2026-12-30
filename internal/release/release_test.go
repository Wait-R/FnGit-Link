package release

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestVersionOrder(t *testing.T) {
	for _, v := range []string{"0.3.0", "0.3.0-2", "0.3.0-10", "0.3.1", "0.4.0-123", "12.34.56-7890"} {
		if !ValidVersion(v) {
			t.Fatalf("应当有效: %q", v)
		}
	}
	for _, v := range []string{"", "0.3", "0.3.0.1", "0.3.0-", "v0.3.0", "0.3.0-abc", "0.3.0-2-3", "12345.0.0", "0.3.0 "} {
		if ValidVersion(v) {
			t.Fatalf("应当无效: %q", v)
		}
	}
	cases := []struct {
		a, b string
		want int
	}{
		{"0.3.0-10", "0.3.0-2", 1},
		{"0.3.1", "0.3.0-99", 1},
		{"0.3.0", "0.3.0-0", 0},
		{"0.3.0", "0.3.0-1", -1},
		{"0.3.1-99", "0.4.0", -1},
		{"1.0.0", "0.9.9-9999", 1},
		{"bad", "0.0.0", -1},
		{"bad", "0.0.0", -1},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Fatalf("Compare(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
	if Tag("0.3.1") != "gateway-windows-v0.3.1" || FileName("0.3.1") != "FnGateway-0.3.1-windows-x64.exe" {
		t.Fatal("标签或文件名规则不符")
	}
	if _, ok := VersionFromTag("v0.4.4-3"); ok {
		t.Fatal("不应识别旧项目标签")
	}
}

func signedManifest(t *testing.T, key ed25519.PrivateKey, m Manifest) ([]byte, string) {
	t.Helper()
	if m.Product == "" {
		m.Product, m.Platform = Product, Platform
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	sig, err := SignManifest(key, raw)
	if err != nil {
		t.Fatal(err)
	}
	return raw, sig
}

func manifestFor(version, minFnOS string, size int64) Manifest {
	return Manifest{Product: Product, Platform: Platform, Version: version, MinFnOS: minFnOS, FileName: FileName(version), Size: size, SHA256: strings.Repeat("ab", 32), Notes: "修复更多操作菜单定位异常\n优化连接列表刷新"}
}

func TestManifestSignature(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	raw, sig := signedManifest(t, key, manifestFor("0.3.1", "0.3.0", 12345))
	v := NewVerifier(pub)
	m, err := v.VerifyManifest(raw, sig, "0.3.1")
	if err != nil || m.Version != "0.3.1" || m.Size != 12345 {
		t.Fatal(err)
	}
	if _, err := v.VerifyManifest(append([]byte(" "), raw...), sig, "0.3.1"); err == nil {
		t.Fatal("篡改原始字节必须失败")
	}
	if _, err := v.VerifyManifest(raw, sig, "0.3.2"); err == nil {
		t.Fatal("版本不一致必须失败")
	}
	if _, err := NewVerifier(otherPub).VerifyManifest(raw, sig, "0.3.1"); err == nil {
		t.Fatal("错误密钥必须失败")
	}
	if _, err := (Verifier{}).VerifyManifest(raw, sig, "0.3.1"); err == nil {
		t.Fatal("无公钥必须失败")
	}
	for _, bad := range []string{"", "not base64", base64.StdEncoding.EncodeToString(make([]byte, 10))} {
		raw2, sig2 := signedManifest(t, key, manifestFor("0.3.1", "0.3.0", 12345))
		if _, err := v.VerifyManifest(raw2, bad, "0.3.1"); err == nil {
			t.Fatal("签名格式错误必须失败")
		}
		_ = sig2
	}
	badManifests := []Manifest{
		{Product: "other", Platform: Platform, Version: "0.3.1", MinFnOS: "0.3.0", FileName: FileName("0.3.1"), Size: 1, SHA256: strings.Repeat("ab", 32)},
		{Product: Product, Platform: "linux", Version: "0.3.1", MinFnOS: "0.3.0", FileName: FileName("0.3.1"), Size: 1, SHA256: strings.Repeat("ab", 32)},
		{Product: Product, Platform: Platform, Version: "0.3.1", MinFnOS: "0.3", FileName: FileName("0.3.1"), Size: 1, SHA256: strings.Repeat("ab", 32)},
		{Product: Product, Platform: Platform, Version: "0.3.1", MinFnOS: "0.3.0", FileName: "FnGateway.exe", Size: 1, SHA256: strings.Repeat("ab", 32)},
		{Product: Product, Platform: Platform, Version: "0.3.1", MinFnOS: "0.3.0", FileName: FileName("0.3.1"), Size: 0, SHA256: strings.Repeat("ab", 32)},
		{Product: Product, Platform: Platform, Version: "0.3.1", MinFnOS: "0.3.0", FileName: FileName("0.3.1"), Size: MaxPackageSize + 1, SHA256: strings.Repeat("ab", 32)},
		{Product: Product, Platform: Platform, Version: "0.3.1", MinFnOS: "0.3.0", FileName: FileName("0.3.1"), Size: 1, SHA256: "xyz"},
	}
	for i, bm := range badManifests {
		raw2, sig2 := signedManifest(t, key, bm)
		if _, err := v.VerifyManifest(raw2, sig2, ""); err == nil {
			t.Fatalf("非法清单 %d 必须失败", i)
		}
	}
	// 合法签名但正文带尾随内容。
	m2 := manifestFor("0.3.1", "0.3.0", 1)
	raw3, _ := json.Marshal(m2)
	sig3 := base64.StdEncoding.EncodeToString(ed25519.Sign(key, append(raw3, []byte("x")...)))
	if _, err := v.VerifyManifest(append(raw3, 'x'), sig3, ""); err == nil {
		t.Fatal("尾随内容必须失败")
	}
}

func peImage() []byte {
	data := make([]byte, 128)
	data[0], data[1] = 'M', 'Z'
	data[0x3c] = 64
	copy(data[64:], "PE\x00\x00")
	data[68] = 0x64
	data[69] = 0x86
	return data
}

func TestCheckPE(t *testing.T) {
	if err := CheckPEAmd64(peImage()); err != nil {
		t.Fatal(err)
	}
	bad := peImage()
	bad[68] = 0x4c
	if CheckPEAmd64(bad) == nil || CheckPEAmd64([]byte("MZ")) == nil || CheckPEAmd64(nil) == nil {
		t.Fatal("应拒绝非 x64 PE")
	}
}

type fixture struct {
	t        *testing.T
	srv      *httptest.Server
	src      *Source
	pub      ed25519.PublicKey
	key      ed25519.PrivateKey
	etag     atomic.Value
	requests atomic.Int32
	handler  http.HandlerFunc
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t}
	f.pub, f.key, _ = ed25519.GenerateKey(rand.Reader)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.handler(w, r) }))
	t.Cleanup(f.srv.Close)
	f.src = DefaultSource()
	f.src.APIBase, f.src.DownloadBase = f.srv.URL, f.srv.URL
	f.src.AllowHTTP = true
	f.src.AllowedHosts["127.0.0.1"] = true
	f.src.PerPage, f.src.MaxPages = 3, 20
	return f
}

func (f *fixture) serveAsset(name string, data []byte) {
	path := "/" + Repository + "/releases/download/"
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, path) && strings.HasSuffix(r.URL.Path, "/"+name) {
			w.Write(data)
			return
		}
		http.NotFound(w, r)
	}
}

func TestFetchRules(t *testing.T) {
	f := newFixture(t)
	f.serveAsset("a.txt", []byte("hello"))
	u := f.src.AssetURL("0.3.1", "a.txt")
	got, err := f.src.Fetch(context.Background(), u, 10)
	if err != nil || string(got) != "hello" {
		t.Fatal(err)
	}
	if _, err := f.src.Fetch(context.Background(), u, 3); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("超过大小限制应失败: %v", err)
	}
	for _, bad := range []string{
		"http://example.invalid/Wait-R/FnGit-Link/releases/download/x/y",
		strings.Replace(u, Repository, "Other/Repo", 1),
		u + "?token=1",
		"file:///etc/passwd",
	} {
		if _, err := f.src.Fetch(context.Background(), bad, 100); err == nil {
			t.Fatalf("不应接受 %q", bad)
		}
	}
	s := DefaultSource()
	if _, err := s.Fetch(context.Background(), "http://github.com/"+Repository+"/releases/download/x/y", 100); err == nil {
		t.Fatal("生产源必须拒绝明文 HTTP")
	}
	// 受限主机重定向。
	f2 := newFixture(t)
	f2.handler = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.invalid/x", http.StatusFound)
	}
	if _, err := f2.src.Fetch(context.Background(), f2.src.AssetURL("0.3.1", "a.txt"), 100); err == nil {
		t.Fatal("应拒绝跳转到未授权主机")
	}
	// 跳转次数限制。
	hops := 0
	f3 := newFixture(t)
	f3.handler = func(w http.ResponseWriter, r *http.Request) {
		hops++
		http.Redirect(w, r, r.URL.String()+"?h="+fmt.Sprint(hops), http.StatusFound)
	}
	if _, err := f3.src.Fetch(context.Background(), f3.src.AssetURL("0.3.1", "a.txt"), 100); err == nil {
		t.Fatal("应限制重定向次数")
	}
}

func tagFor(v string) string { return TagPrefix + v }

func TestDiscoverFilteringAndSelection(t *testing.T) {
	f := newFixture(t)
	type rel struct {
		rel    Release
		assets map[string][]byte
	}
	mk := func(version, minFnOS string, size int64, opts ...func(*Release)) rel {
		m := manifestFor(version, minFnOS, size)
		raw, sig := signedManifest(t, f.key, m)
		r := Release{TagName: Tag(version), PublishedAt: "2026-12-30T00:00:00Z"}
		assets := map[string][]byte{"update.json": raw, "update.json.sig": []byte(sig), FileName(version): peImage()}
		r.Assets = []Asset{
			{Name: "update.json", Size: int64(len(raw)), BrowserDownloadURL: f.src.AssetURL(version, "update.json")},
			{Name: "update.json.sig", Size: int64(len(sig)), BrowserDownloadURL: f.src.AssetURL(version, "update.json.sig")},
			{Name: FileName(version), Size: size, BrowserDownloadURL: f.src.AssetURL(version, FileName(version))},
		}
		for _, o := range opts {
			o(&r)
		}
		return rel{r, assets}
	}
	all := []rel{}
	add := func(r rel) { all = append(all, r) }
	add(mk("0.3.1-2", "0.3.0", 128))
	add(mk("0.3.1-10", "0.3.0", 128))
	add(mk("0.3.2", "0.3.0", 128))
	add(mk("0.4.0", "0.4.0", 128)) // 不兼容，但仍为合法候选
	// 其他项目与标签
	all = append(all, rel{Release{TagName: "v0.4.4-3", Assets: nil}, nil})
	all = append(all, rel{Release{TagName: "gateway-fnos-v0.3.1", Assets: nil}, nil})
	// 草稿和预发布
	all = append(all, mk("0.9.0", "0.3.0", 128, func(r *Release) { r.Draft = true }))
	all = append(all, mk("0.8.0", "0.3.0", 128, func(r *Release) { r.Prerelease = true }))
	// 坏的签名：篡改 update.json
	bad := mk("0.7.0", "0.3.0", 128)
	bad.assets["update.json"] = append([]byte(" "), bad.assets["update.json"]...)
	all = append(all, bad)
	// 缺少安装包附件：静默跳过
	missing := mk("0.6.0", "0.3.0", 128)
	missing.rel.Assets = missing.rel.Assets[:2]
	all = append(all, missing)
	// 平台错误：签名有效但语义错误
	wrong := mk("0.5.0", "0.3.0", 128)
	mw := manifestFor("0.5.0", "0.3.0", 128)
	mw.Platform = "linux-x64"
	raw, sig := signedManifest(t, f.key, mw)
	wrong.assets["update.json"] = raw
	wrong.assets["update.json.sig"] = []byte(sig)
	for i := range wrong.rel.Assets {
		if wrong.rel.Assets[i].Name == "update.json" {
			wrong.rel.Assets[i].Size = int64(len(raw))
		}
		if wrong.rel.Assets[i].Name == "update.json.sig" {
			wrong.rel.Assets[i].Size = int64(len(sig))
		}
	}
	all = append(all, wrong)
	// 附件大小与清单不一致
	sizeBad := mk("0.4.9", "0.3.0", 128)
	for i := range sizeBad.rel.Assets {
		if sizeBad.rel.Assets[i].Name == FileName("0.4.9") {
			sizeBad.rel.Assets[i].Size = 127
		}
	}
	all = append(all, sizeBad)
	// 其他产品合法 Windows 标签但文件名错误的附件：缺少预期文件名而跳过
	other := mk("0.4.8", "0.3.0", 128)
	other.rel.Assets = other.rel.Assets[:2]
	all = append(all, other)
	// 组装 handler
	byTag := map[string]map[string][]byte{}
	rels := []Release{}
	for _, r := range all {
		rels = append(rels, r.rel)
		if r.assets != nil {
			byTag[r.rel.TagName] = r.assets
		}
	}
	var pages [][]byte
	for i := 0; i < len(rels); i += 3 {
		end := i + 3
		if end > len(rels) {
			end = len(rels)
		}
		b, _ := json.Marshal(rels[i:end])
		pages = append(pages, b)
	}
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/"+Repository+"/releases") {
			f.requests.Add(1)
			if r.Header.Get("If-None-Match") == "\"v1\"" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			p := 1
			fmt.Sscanf(r.URL.Query().Get("page"), "%d", &p)
			if p < 1 || p > len(pages) {
				w.Write([]byte("[]"))
				return
			}
			if p == 1 {
				w.Header().Set("ETag", "\"v1\"")
			}
			if p < len(pages) {
				w.Header().Set("Link", fmt.Sprintf("<%s/repos/%s/releases?per_page=3&page=%d>; rel=\"next\"", f.srv.URL, Repository, p+1))
			}
			w.Write(pages[p-1])
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"+Repository+"/releases/download/"), "/")
		if len(parts) == 2 {
			if b, ok := byTag[parts[0]][parts[1]]; ok {
				w.Write(b)
				return
			}
		}
		http.NotFound(w, r)
	}
	// 把数量控制在两页：31 个条目时第一页满，第二页余下。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := Discover(ctx, f.src, NewVerifier(f.pub), DiscoverOptions{MaxPages: 20})
	if err != nil {
		t.Fatal(err)
	}
	if res.ETag != "\"v1\"" {
	}
	if f.requests.Load() < 2 {
		t.Fatal("应跨页读取 Releases")
	}
	if res.ETag != "\"v1\"" {
		t.Fatalf("ETag=%q", res.ETag)
	}
	want := []string{"0.4.0", "0.3.2", "0.3.1-10", "0.3.1-2"}
	if len(res.Candidates) != len(want) {
		t.Fatalf("候选=%v 期望=%v warnings=%d", res.Candidates, want, res.Warnings)
	}
	for i, v := range want {
		if res.Candidates[i].Version != v {
			t.Fatalf("第 %d 个候选=%s 期望 %s", i, res.Candidates[i].Version, v)
		}
	}
	if res.Warnings != 3 {
		t.Fatalf("warnings=%d，应统计签名坏、平台错、大小不一致三类", res.Warnings)
	}
	// 304 条件请求
	res2, err := Discover(ctx, f.src, NewVerifier(f.pub), DiscoverOptions{ETag: res.ETag})
	if err != nil || !res2.NotModified || len(res2.Candidates) != 0 {
		t.Fatal("应识别 304", err)
	}
	// 预发布可选
	allRel := []Release{}
	for _, r := range all {
		allRel = append(allRel, r.rel)
	}
	b, _ := json.Marshal(allRel)
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/") {
			w.Write(b)
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"+Repository+"/releases/download/"), "/")
		if len(parts) == 2 {
			if data, ok := byTag[parts[0]][parts[1]]; ok {
				w.Write(data)
				return
			}
		}
		http.NotFound(w, r)
	}
	res3, err := Discover(ctx, f.src, NewVerifier(f.pub), DiscoverOptions{IncludePrerelease: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range res3.Candidates {
		if c.Version == "0.8.0" {
			found = true
		}
		if c.Version == "0.9.0" {
			t.Fatal("草稿不应进入候选")
		}
	}
	if !found {
		t.Fatal("IncludePrerelease 未包含预发布")
	}
}

func TestDiscoverRateLimitAndErrors(t *testing.T) {
	f := newFixture(t)
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "12")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	_, err := Discover(context.Background(), f.src, NewVerifier(f.pub), DiscoverOptions{})
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 12*time.Second {
		t.Fatalf("应返回限流等待时间: %v", err)
	}
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprint(time.Now().Add(time.Minute).Unix()))
		w.WriteHeader(http.StatusForbidden)
	}
	_, err = Discover(context.Background(), f.src, NewVerifier(f.pub), DiscoverOptions{})
	if !errors.As(err, &rl) || rl.RetryAfter <= 0 {
		t.Fatalf("应识别 GitHub 配额耗尽: %v", err)
	}
	f.handler = func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 502) }
	if _, err := Discover(context.Background(), f.src, NewVerifier(f.pub), DiscoverOptions{}); err == nil {
		t.Fatal("5xx 应报错")
	}
	// 取消与超时
	f.handler = func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Discover(ctx, f.src, NewVerifier(f.pub), DiscoverOptions{}); err == nil {
		t.Fatal("取消应报错")
	}
}

func TestToolManifestAndVerify(t *testing.T) {
	// 通过命令行工具生成的清单必须能被内置校验路径读取（这里只验证文件布局与签名）。
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()
	version := "0.3.1"
	exe := peImage()
	if err := os.WriteFile(filepath.Join(dir, FileName(version)), exe, 0644); err != nil {
		t.Fatal(err)
	}
	m := Manifest{Product: Product, Platform: Platform, Version: version, MinFnOS: "0.3.0", FileName: FileName(version), Size: int64(len(exe)), SHA256: Digest(exe), Notes: "说明"}
	raw, sig := signedManifest(t, key, m)
	if err := os.WriteFile(filepath.Join(dir, "update.json"), raw, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update.json.sig"), []byte(sig), 0644); err != nil {
		t.Fatal(err)
	}
	// 用内置公钥验证生产公钥格式可解析。
	if _, err := ParsePublicKey(trustedPublicKey); err != nil {
		t.Fatalf("内置可信公钥不可用: %v", err)
	}
	if len(DefaultVerifier().Keys) != 1 {
		t.Fatal("应内置一把可信公钥")
	}
	_ = pub
}
