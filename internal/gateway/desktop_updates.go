package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fngitlink/internal/link"
	rel "fngitlink/internal/release"
)

// 桌面客户端更新缓存与状态独立存放在应用数据目录下，不触碰账号规则和授权文件。
const (
	desktopDirName           = "desktop-updates"
	desktopKeepVersions      = 2
	desktopDefaultInterval   = 30 * time.Minute
	desktopDefaultRetryBase  = time.Minute
	desktopDefaultRetryMax   = 30 * time.Minute
	desktopDefaultCheckLimit = 15 * time.Second
	desktopDefaultDownLimit  = 20 * time.Minute
	desktopStateFileName     = "state.json"
	desktopSettingsFileName  = "settings.json"
	desktopSignatureNote     = "发布清单使用 Ed25519 签名，安装包已核对 SHA-256"
)

type desktopSettings struct {
	AutoCheck    bool `json:"autoCheck"`
	AutoDownload bool `json:"autoDownload"`
}

type desktopStateFile struct {
	Current     string `json:"current,omitempty"`
	LastCheck   int64  `json:"lastCheck,omitempty"`
	LastAttempt int64  `json:"lastAttempt,omitempty"`
}

type cachedDesktop struct {
	rel.Manifest
	RawManifest []byte
	Signature   string
	Tag         string
	PublishedAt string
	GitHubURL   string
	File        string
	Info        os.FileInfo
	Dir         string
}

type desktopManager struct {
	g   *Gateway
	dir string

	mu           sync.Mutex
	settings     desktopSettings
	versions     map[string]*cachedDesktop
	current      string
	discovered   map[string]rel.Candidate
	etag         string
	pending      *rel.Candidate
	blocked      *rel.Candidate
	lastCheck    int64
	lastAttempt  int64
	lastError    string
	failures     int
	retryUntil   time.Time
	checking     bool
	checkDone    chan struct{}
	downloading  bool
	downloadVer  string
	downloadSize int64
	downloadDone chan struct{}
	inUse        map[string]int
	sweepPending bool
	wake         chan struct{}

	progress        atomic.Int64
	interval        time.Duration
	retryBase       time.Duration
	retryMax        time.Duration
	checkTimeout    time.Duration
	downloadTimeout time.Duration
	source          *rel.Source
	verifier        *rel.Verifier
	now             func() time.Time
	ctx             context.Context
	cancel          context.CancelFunc
}

func newDesktopManager(g *Gateway, source *rel.Source, verifier *rel.Verifier) *desktopManager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &desktopManager{
		g: g, dir: filepath.Join(g.root, desktopDirName), source: source, verifier: verifier,
		settings: desktopSettings{AutoCheck: true, AutoDownload: true},
		versions: map[string]*cachedDesktop{}, discovered: map[string]rel.Candidate{},
		inUse: map[string]int{}, wake: make(chan struct{}, 1),
		interval: desktopDefaultInterval, retryBase: desktopDefaultRetryBase, retryMax: desktopDefaultRetryMax,
		checkTimeout: desktopDefaultCheckLimit, downloadTimeout: desktopDefaultDownLimit,
		now: time.Now, ctx: ctx, cancel: cancel,
	}
	m.load()
	return m
}

func (m *desktopManager) verifierOrDefault() rel.Verifier {
	if m.verifier != nil {
		return *m.verifier
	}
	return rel.DefaultVerifier()
}

func (m *desktopManager) sourceOrDefault() *rel.Source {
	if m.source != nil {
		return m.source
	}
	return rel.DefaultSource()
}

func (m *desktopManager) builtinPackage() (helperPackage, string, bool) {
	snap := m.g.helperSnapshot()
	for _, p := range snap.Packages {
		if p.Platform == rel.Platform {
			return p, snap.Version, true
		}
	}
	return helperPackage{}, snap.Version, false
}

func (m *desktopManager) compatible(minFnOS string) bool {
	if !rel.ValidVersion(minFnOS) {
		return false
	}
	server := m.g.releaseVersion()
	if !rel.ValidVersion(server) {
		return true // 开发版或未注入版本时不做限制
	}
	return rel.Compare(server, minFnOS) >= 0
}

func (m *desktopManager) load() {
	if os.MkdirAll(m.dir, 0700) != nil {
		return
	}
	if data, err := os.ReadFile(filepath.Join(m.dir, desktopSettingsFileName)); err == nil && len(data) <= 4096 {
		var raw struct {
			AutoCheck    *bool `json:"autoCheck"`
			AutoDownload *bool `json:"autoDownload"`
		}
		if json.Unmarshal(data, &raw) == nil {
			if raw.AutoCheck != nil {
				m.settings.AutoCheck = *raw.AutoCheck
			}
			if raw.AutoDownload != nil {
				m.settings.AutoDownload = *raw.AutoDownload
			}
		}
	}
	var st desktopStateFile
	if data, err := os.ReadFile(filepath.Join(m.dir, desktopStateFileName)); err == nil && len(data) <= 4096 {
		if json.Unmarshal(data, &st) == nil {
			m.lastCheck, m.lastAttempt = st.LastCheck, st.LastAttempt
			if rel.ValidVersion(st.Current) {
				m.current = st.Current
			}
		}
	}
	// 清理未提交的临时下载，避免中断后的残片被当成缓存。
	if os.RemoveAll(filepath.Join(m.dir, "tmp")) != nil {
		log.Print("无法清理桌面客户端临时下载目录")
	}
	entries, _ := os.ReadDir(filepath.Join(m.dir, "versions"))
	for _, ent := range entries {
		version := ent.Name()
		if !ent.IsDir() || !rel.ValidVersion(version) {
			continue
		}
		dir := filepath.Join(m.dir, "versions", version)
		pkg, err := m.loadCached(dir, version)
		if err != nil {
			log.Printf("忽略无效的桌面客户端缓存：%s", version)
			_ = os.RemoveAll(dir)
			continue
		}
		m.versions[version] = pkg
	}
	m.reconcileLocked()
}

func (m *desktopManager) loadCached(dir, version string) (*cachedDesktop, error) {
	if !rel.ValidVersion(version) || filepath.Base(dir) != version {
		return nil, errors.New("invalid cached version")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "update.json"))
	if err != nil || len(raw) == 0 || len(raw) > rel.MaxManifestSize {
		return nil, errors.New("cached manifest missing")
	}
	sig, err := os.ReadFile(filepath.Join(dir, "update.json.sig"))
	if err != nil || len(sig) == 0 || len(sig) > rel.MaxSignature {
		return nil, errors.New("cached signature missing")
	}
	manifest, err := m.verifierOrDefault().VerifyManifest(raw, string(sig), version)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, manifest.FileName)
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() != manifest.Size {
		return nil, errors.New("cached installer invalid")
	}
	if digestFile(file, manifest.Size) != manifest.SHA256 {
		return nil, errors.New("cached installer digest mismatch")
	}
	if err := checkPEFile(file); err != nil {
		return nil, err
	}
	p := &cachedDesktop{Manifest: manifest, RawManifest: append([]byte(nil), raw...), Signature: string(sig), File: file, Info: info, Dir: dir}
	var origin struct {
		Tag, PublishedAt, GitHubURL string
	}
	if data, err := os.ReadFile(filepath.Join(dir, "origin.json")); err == nil && len(data) < 4096 {
		_ = json.Unmarshal(data, &origin)
	}
	if origin.Tag == rel.Tag(version) {
		p.Tag = origin.Tag
		p.PublishedAt = origin.PublishedAt
		if len(origin.GitHubURL) <= 512 && (strings.HasPrefix(origin.GitHubURL, "https://") || strings.HasPrefix(origin.GitHubURL, "http://")) {
			p.GitHubURL = origin.GitHubURL
		}
	}
	return p, nil
}

func digestFile(path string, size int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, size+1))
	if err != nil || n != size {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func checkPEFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 64)
	if _, err := io.ReadFull(f, head); err != nil || head[0] != 'M' || head[1] != 'Z' {
		return errors.New("installer is not a Windows executable")
	}
	off := int(head[0x3c]) | int(head[0x3d])<<8 | int(head[0x3e])<<16 | int(head[0x3f])<<24
	if off < 0 || off > rel.MaxPackageSize {
		return errors.New("installer PE header invalid")
	}
	buf := make([]byte, 6)
	if _, err := f.ReadAt(buf, int64(off)); err != nil || string(buf[:4]) != "PE\x00\x00" || (uint16(buf[4])|uint16(buf[5])<<8) != 0x8664 {
		return errors.New("installer is not Windows x64")
	}
	return nil
}

func (m *desktopManager) persistStateLocked() {
	st := desktopStateFile{Current: m.current, LastCheck: m.lastCheck, LastAttempt: m.lastAttempt}
	if saveJSON(m.dir, desktopStateFileName, st) != nil {
		log.Print("无法保存桌面客户端更新状态")
	}
}

// reconcileLocked 重新计算推荐版本、待缓存版本与不兼容的最新发布。调用时必须持有 m.mu。
func (m *desktopManager) reconcileLocked() *rel.Candidate {
	pkg, builtinVersion, hasBuiltin := m.builtinPackage()
	for v, c := range m.discovered {
		if cached := m.versions[v]; cached != nil && cached.SHA256 != c.SHA256 {
			delete(m.discovered, v)
			continue
		}
		if hasBuiltin && v == builtinVersion && pkg.SHA256 != c.SHA256 {
			delete(m.discovered, v)
		}
	}
	if m.current != "" {
		if cached := m.versions[m.current]; cached == nil || !m.compatible(cached.MinFnOS) {
			m.current = ""
		}
	}
	bestCached := ""
	for v, cached := range m.versions {
		if !m.compatible(cached.MinFnOS) {
			continue
		}
		if bestCached == "" || rel.Compare(v, bestCached) > 0 {
			bestCached = v
		}
	}
	recommended := builtinVersion
	if bestCached != "" && (recommended == "" || rel.Compare(bestCached, recommended) > 0) {
		recommended = bestCached
	}
	if m.current != "" && rel.Compare(m.current, recommended) > 0 {
		recommended = m.current
	}
	var bestDiscovered, latest *rel.Candidate
	for v := range m.discovered {
		c := m.discovered[v]
		if latest == nil || rel.Compare(c.Version, latest.Version) > 0 {
			cc := c
			latest = &cc
		}
		if !m.compatible(c.MinFnOS) {
			continue
		}
		if bestDiscovered == nil || rel.Compare(c.Version, bestDiscovered.Version) > 0 {
			cc := c
			bestDiscovered = &cc
		}
	}
	m.pending = nil
	if bestDiscovered != nil && (recommended != "" && rel.Compare(bestDiscovered.Version, recommended) > 0 || recommended == "") {
		cc := *bestDiscovered
		m.pending = &cc
	}
	m.blocked = nil
	if latest != nil && !m.compatible(latest.MinFnOS) && (recommended == "" || rel.Compare(latest.Version, recommended) > 0) {
		cc := *latest
		m.blocked = &cc
	}
	if bestCached != "" && rel.Compare(bestCached, m.current) > 0 {
		m.current = bestCached
	}
	return m.pending
}

func (m *desktopManager) cachedView(p *cachedDesktop, builtinVersion string) desktopVersionView {
	return desktopVersionView{
		Version: p.Version, Name: p.FileName, Size: p.Size, SHA256: p.SHA256, MinFnOS: p.MinFnOS,
		Notes: p.Notes, GitHubURL: p.GitHubURL, Source: "cache", Builtin: p.Version == builtinVersion,
		Compatible: true, Cached: true, Downloadable: true,
	}
}

func (m *desktopManager) builtinView(pkg helperPackage, version string) desktopVersionView {
	view := desktopVersionView{Version: version, Name: pkg.Name, Size: pkg.Size, SHA256: pkg.SHA256, Source: "builtin", Builtin: true, Compatible: true, Downloadable: true}
	if c, ok := m.discovered[version]; ok && c.SHA256 == pkg.SHA256 && c.Size == pkg.Size && m.compatible(c.MinFnOS) {
		view.GitHubURL, view.Notes, view.MinFnOS = c.GitHubURL, c.Notes, c.MinFnOS
	}
	return view
}

func (m *desktopManager) recommendedViewLocked() desktopVersionView {
	pkg, builtinVersion, hasBuiltin := m.builtinPackage()
	bestCached := ""
	for v, cached := range m.versions {
		if !m.compatible(cached.MinFnOS) {
			continue
		}
		if bestCached == "" || rel.Compare(v, bestCached) > 0 {
			bestCached = v
		}
	}
	if bestCached != "" && (!hasBuiltin || rel.Compare(bestCached, builtinVersion) > 0) {
		return m.cachedView(m.versions[bestCached], builtinVersion)
	}
	if hasBuiltin {
		return m.builtinView(pkg, builtinVersion)
	}
	return desktopVersionView{}
}

func (m *desktopManager) statusLocked(admin bool) desktopStatusView {
	m.reconcileLocked()
	pkg, builtinVersion, hasBuiltin := m.builtinPackage()
	v := desktopStatusView{
		ServerVersion: m.g.releaseVersion(), BuiltinVersion: builtinVersion,
		History: []desktopVersionView{}, Admin: admin,
		Checking: m.checking, Downloading: m.downloading, DownloadVersion: m.downloadVer,
		Downloaded: m.progress.Load(), DownloadSize: m.downloadSize,
		LastCheck: m.lastCheck, LastAttempt: m.lastAttempt, LastError: m.lastError,
		AutoCheck: m.settings.AutoCheck, AutoDownload: m.settings.AutoDownload, SignatureNote: desktopSignatureNote,
	}
	v.Recommended = m.recommendedViewLocked()
	for version, cached := range m.versions {
		if !m.compatible(cached.MinFnOS) {
			continue
		}
		v.History = append(v.History, m.cachedView(cached, builtinVersion))
		_ = version
	}
	if hasBuiltin && m.versions[builtinVersion] == nil {
		v.History = append(v.History, m.builtinView(pkg, builtinVersion))
	}
	sort.SliceStable(v.History, func(i, j int) bool {
		return rel.Compare(v.History[i].Version, v.History[j].Version) > 0
	})
	candidate := m.pending
	if candidate == nil {
		candidate = m.blocked
	}
	if candidate != nil {
		v.LatestVersion = candidate.Version
		v.LatestMinFnOS = candidate.MinFnOS
		v.LatestNotes = candidate.Notes
		v.LatestSHA256 = candidate.SHA256
		v.LatestSize = candidate.Size
		v.LatestGitHubURL = candidate.GitHubURL
		v.LatestCompatible = m.compatible(candidate.MinFnOS)
		if m.pending != nil {
			v.PendingVersion = m.pending.Version
			v.UpdateAvailable = true
		}
	} else if v.Recommended.Version != "" {
		v.LatestVersion = v.Recommended.Version
		v.LatestMinFnOS = v.Recommended.MinFnOS
		v.LatestNotes = v.Recommended.Notes
		v.LatestSHA256 = v.Recommended.SHA256
		v.LatestSize = v.Recommended.Size
		v.LatestGitHubURL = v.Recommended.GitHubURL
		v.LatestCompatible = true
	}
	if v.Recommended.Version != "" && v.LatestVersion != "" && !v.LatestCompatible {
		v.Requirement = "需要飞牛端 " + v.LatestMinFnOS + " 或更高版本"
	}
	if v.Recommended.Version == "" && v.LatestVersion == "" {
		v.Requirement = "尚未找到可用的 Windows 客户端安装包"
	}
	return v
}

func (m *desktopManager) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *desktopManager) startCheck() {
	m.mu.Lock()
	if m.checking {
		m.mu.Unlock()
		return
	}
	m.checking = true
	done := make(chan struct{})
	m.checkDone = done
	m.mu.Unlock()
	go func() {
		_ = m.runCheck()
		m.mu.Lock()
		m.checking = false
		m.checkDone = nil
		m.mu.Unlock()
		close(done)
	}()
}

func (m *desktopManager) Check(ctx context.Context) {
	m.startCheck()
	m.mu.Lock()
	done := m.checkDone
	m.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (m *desktopManager) isChecking() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checking
}

func (m *desktopManager) runCheck() error {
	limit := m.checkTimeout
	if limit <= 0 {
		limit = desktopDefaultCheckLimit
	}
	ctx, cancel := context.WithTimeout(m.ctx, limit)
	defer cancel()
	now := m.now()
	m.mu.Lock()
	m.lastAttempt = now.Unix()
	etag := m.etag
	src := m.source
	verifier := m.verifier
	m.persistStateLocked()
	m.mu.Unlock()
	if src == nil {
		src = rel.DefaultSource()
	}
	var v rel.Verifier
	if verifier != nil {
		v = *verifier
	} else {
		v = rel.DefaultVerifier()
	}
	_, builtin, _ := m.builtinPackage()
	res, err := rel.Discover(ctx, src, v, rel.DiscoverOptions{ETag: etag, ServerVersion: m.g.releaseVersion(), BuiltinVersion: builtin})
	now = m.now()
	m.mu.Lock()
	if err != nil {
		msg := "检查更新失败，继续提供本地缓存的客户端。"
		var rl *rel.RateLimitError
		if errors.As(err, &rl) {
			msg = "GitHub 请求受限，将稍后自动重试。"
			wait := rl.RetryAfter
			if wait < time.Second {
				wait = time.Second
			}
			m.retryUntil = now.Add(wait)
		} else {
			m.failures++
			if m.failures > 10 {
				m.failures = 10
			}
			m.retryUntil = time.Time{}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				msg = "连接 GitHub 超时，继续提供本地缓存的客户端。"
			}
		}
		m.lastError = msg
		m.persistStateLocked()
		m.mu.Unlock()
		m.poke()
		return err
	}
	m.failures = 0
	m.retryUntil = time.Time{}
	if res.NotModified {
		m.lastCheck = now.Unix()
		m.lastError = ""
	} else {
		warnings := res.Warnings
		next := map[string]rel.Candidate{}
		pkg, builtinVersion, hasBuiltin := m.builtinPackage()
		for _, c := range res.Candidates {
			if cached := m.versions[c.Version]; cached != nil && cached.SHA256 != c.SHA256 {
				warnings++
				continue
			}
			if hasBuiltin && c.Version == builtinVersion && pkg.SHA256 != c.SHA256 {
				warnings++
				continue
			}
			next[c.Version] = c
		}
		m.discovered = next
		m.etag = res.ETag
		m.lastCheck = now.Unix()
		if warnings > 0 {
			// 列表的 ETag 不反映附件的临时读取失败，必须重新拉清单。
			m.etag = ""
			m.lastError = "部分发布清单或附件未通过校验，已忽略这些版本；当前继续提供已验证的安装包。"
		} else {
			m.lastError = ""
		}
	}
	pending := m.reconcileLocked()
	auto := m.settings.AutoDownload
	m.persistStateLocked()
	m.mu.Unlock()
	m.poke()
	if pending != nil && auto {
		m.startDownload(*pending)
	}
	return nil
}

type progressWriter struct {
	m *desktopManager
	w io.Writer
	n int64
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.n += int64(n)
		p.m.progress.Store(p.n)
	}
	return n, err
}

func (m *desktopManager) startDownload(c rel.Candidate) {
	m.mu.Lock()
	if m.downloading {
		m.mu.Unlock()
		return
	}
	if cached := m.versions[c.Version]; cached != nil && cached.SHA256 == c.SHA256 {
		m.mu.Unlock()
		return
	}
	if !m.compatible(c.MinFnOS) {
		m.mu.Unlock()
		return
	}
	m.downloading = true
	m.downloadVer = c.Version
	m.downloadSize = c.Size
	m.progress.Store(0)
	done := make(chan struct{})
	m.downloadDone = done
	m.mu.Unlock()
	go func() {
		err := m.download(c)
		m.mu.Lock()
		m.downloading = false
		m.downloadDone = nil
		m.downloadVer = ""
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				m.lastError = "下载新版本超时或已取消，继续提供原有安装包。"
			} else {
				m.lastError = "新版本下载或校验失败，继续提供原有安装包。"
			}
			m.downloadSize = 0
		} else {
			m.downloadSize = 0
			m.progress.Store(c.Size)
			m.lastError = ""
			m.reconcileLocked()
		}
		m.persistStateLocked()
		m.mu.Unlock()
		if err == nil {
			m.prune()
		}
		m.poke()
		close(done)
	}()
}

func (m *desktopManager) download(c rel.Candidate) error {
	if !rel.ValidVersion(c.Version) || len(c.RawManifest) == 0 || c.Signature == "" || c.GitHubURL == "" {
		return errors.New("candidate invalid")
	}
	limit := m.downloadTimeout
	if limit <= 0 {
		limit = desktopDefaultDownLimit
	}
	ctx, cancel := context.WithTimeout(m.ctx, limit)
	defer cancel()
	tmpDir := filepath.Join(m.dir, "tmp")
	if os.MkdirAll(tmpDir, 0700) != nil {
		return errors.New("cannot create temp dir")
	}
	part, err := os.CreateTemp(tmpDir, "download-*.part")
	if err != nil {
		return err
	}
	partPath := part.Name()
	defer os.Remove(partPath)
	hasher := sha256.New()
	pw := &progressWriter{m: m, w: io.MultiWriter(part, hasher)}
	src := m.sourceOrDefault()
	n, err := src.Download(ctx, c.GitHubURL, c.Size, pw)
	if err == nil && n != c.Size {
		err = rel.ErrTooLarge
	}
	if err == nil {
		err = part.Sync()
	}
	if cerr := part.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(hasher.Sum(nil)) != c.SHA256 {
		return errors.New("digest mismatch")
	}
	if err := checkPEFile(partPath); err != nil {
		return err
	}
	finalDir := filepath.Join(m.dir, "versions", c.Version)
	if os.MkdirAll(finalDir, 0700) != nil {
		return errors.New("cannot create version dir")
	}
	if writeFileAtomic(filepath.Join(finalDir, "update.json"), c.RawManifest) != nil {
		return errors.New("cannot store manifest")
	}
	if writeFileAtomic(filepath.Join(finalDir, "update.json.sig"), []byte(c.Signature)) != nil {
		return errors.New("cannot store signature")
	}
	origin, _ := json.Marshal(map[string]string{"tag": c.Tag, "publishedAt": c.PublishedAt, "githubURL": c.GitHubURL})
	if writeFileAtomic(filepath.Join(finalDir, "origin.json"), origin) != nil {
		return errors.New("cannot store origin")
	}
	target := filepath.Join(finalDir, c.FileName)
	if err := os.Rename(partPath, target); err != nil {
		if err := copyFile(partPath, target); err != nil {
			return err
		}
	}
	pkg, err := m.loadCached(finalDir, c.Version)
	if err != nil {
		_ = os.RemoveAll(finalDir)
		return err
	}
	m.mu.Lock()
	m.versions[c.Version] = pkg
	m.mu.Unlock()
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err == nil {
		err = tmp.Close()
	} else {
		tmp.Close()
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(name, 0600); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func (m *desktopManager) prune() {
	m.mu.Lock()
	var all []string
	for v := range m.versions {
		all = append(all, v)
	}
	sort.Slice(all, func(i, j int) bool { return rel.Compare(all[i], all[j]) > 0 })
	var remove []string
	for i, v := range all {
		if i < desktopKeepVersions {
			continue
		}
		if m.inUse[v] > 0 {
			m.sweepPending = true
			continue
		}
		remove = append(remove, v)
	}
	for _, v := range remove {
		if p := m.versions[v]; p != nil {
			delete(m.versions, v)
			if m.current == v {
				m.current = ""
			}
			_ = os.RemoveAll(p.Dir)
		}
	}
	if len(remove) > 0 {
		m.reconcileLocked()
		m.persistStateLocked()
	}
	m.mu.Unlock()
}

func (m *desktopManager) acquire(version string) {
	if version == "" {
		return
	}
	m.mu.Lock()
	m.inUse[version]++
	m.mu.Unlock()
}

func (m *desktopManager) release(version string) {
	if version == "" {
		return
	}
	m.mu.Lock()
	m.inUse[version]--
	if m.inUse[version] <= 0 {
		delete(m.inUse, version)
	}
	sweep := m.sweepPending
	m.sweepPending = false
	m.mu.Unlock()
	if sweep {
		m.prune()
	}
}

func (m *desktopManager) invalidateCached(version string) {
	m.mu.Lock()
	pkg := m.versions[version]
	if pkg != nil {
		delete(m.versions, version)
		if m.current == version {
			m.current = ""
		}
		m.sweepPending = true
		m.reconcileLocked()
		m.persistStateLocked()
	}
	m.mu.Unlock()
	if pkg != nil {
		_ = os.RemoveAll(pkg.Dir)
	}
}

func (m *desktopManager) resolvePackage(name string) (helperPackage, string, bool) {
	m.mu.Lock()
	m.reconcileLocked()
	var cached *cachedDesktop
	for v, p := range m.versions {
		if p.FileName == name && m.compatible(p.MinFnOS) {
			cached, _ = p, v
			break
		}
	}
	m.mu.Unlock()
	if cached != nil {
		return helperPackage{Platform: rel.Platform, Name: cached.FileName, SHA256: cached.SHA256, Size: cached.Size, file: cached.File, info: cached.Info}, cached.Version, true
	}
	snap := m.g.helperSnapshot()
	for _, pkg := range snap.Packages {
		if pkg.Name == name {
			return pkg, "", true
		}
	}
	return helperPackage{}, "", false
}

func (m *desktopManager) oldHelperIndex() (downloads, bool) {
	m.mu.Lock()
	m.reconcileLocked()
	view := m.recommendedViewLocked()
	m.mu.Unlock()
	if view.Version == "" || view.Name == "" || view.Size == 0 {
		return downloads{}, false
	}
	return downloads{Version: view.Version, Packages: []helperPackage{{Platform: rel.Platform, Name: view.Name, SHA256: view.SHA256, Size: view.Size}}}, true
}

func (m *desktopManager) autoCheck() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings.AutoCheck
}

func (m *desktopManager) nextWaitLocked(now time.Time) time.Duration {
	if !m.settings.AutoCheck {
		return m.interval
	}
	wait := m.interval
	if m.failures > 0 {
		d := m.retryBase
		for i := 1; i < m.failures && d < m.retryMax; i++ {
			d *= 2
		}
		if d > m.retryMax {
			d = m.retryMax
		}
		if wait > d {
			wait = d
		}
	}
	if m.retryUntil.After(now) {
		d := m.retryUntil.Sub(now)
		if wait > d {
			wait = d
		}
	}
	if wait < 50*time.Millisecond {
		wait = 50 * time.Millisecond
	}
	return wait
}

func (m *desktopManager) dueForAutoCheck(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.settings.AutoCheck || m.checking {
		return false
	}
	if m.lastAttempt == 0 {
		return true
	}
	wait := m.nextWaitLocked(now)
	return now.Sub(time.Unix(m.lastAttempt, 0)) >= wait
}

func (g *Gateway) DesktopUpdateLoop(ctx context.Context) {
	m := g.desktop
	if m == nil {
		return
	}
	defer m.cancel()
	if m.autoCheck() {
		m.startCheck()
	}
	for {
		m.mu.Lock()
		now := m.now()
		wait := m.nextWaitLocked(now)
		m.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.wake:
			timer.Stop()
			m.mu.Lock()
			due := m.settings.AutoCheck && !m.checking && (m.lastAttempt == 0 || m.now().Sub(time.Unix(m.lastAttempt, 0)) >= m.nextWaitLocked(m.now()))
			m.mu.Unlock()
			if due {
				m.startCheck()
			}
		case <-timer.C:
			if m.autoCheck() && !m.isChecking() {
				m.startCheck()
			}
		}
	}
}

func (g *Gateway) desktopHTTP(w http.ResponseWriter, r *http.Request, uid, path string) {
	m := g.desktop
	if m == nil {
		problem(w, 503, "客户端更新服务不可用")
		return
	}
	admin := g.manages(uid, isAdmin(r))
	if path == "/v1/desktop" && r.Method == http.MethodGet {
		m.mu.Lock()
		view := m.statusLocked(admin)
		m.mu.Unlock()
		jsonReply(w, view)
		return
	}
	if r.Method != http.MethodPost || !strings.HasPrefix(path, "/v1/desktop/") {
		problem(w, 405, "请求方式不支持")
		return
	}
	if !admin {
		problem(w, 403, "仅安装管理账号可修改更新设置")
		return
	}
	if _, ok := pageOrigin(r); !ok || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		problem(w, 403, "请在应用页面操作")
		return
	}
	switch path {
	case "/v1/desktop/check":
		ctx, cancel := context.WithTimeout(r.Context(), 16*time.Second)
		defer cancel()
		// 管理员手动刷新不复用上一次的列表条件。
		m.mu.Lock()
		m.etag = ""
		m.mu.Unlock()
		m.Check(ctx)
	case "/v1/desktop/settings":
		var in struct {
			AutoCheck    *bool `json:"AutoCheck"`
			AutoDownload *bool `json:"AutoDownload"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF || (in.AutoCheck == nil && in.AutoDownload == nil) {
			problem(w, 400, "更新设置格式错误")
			return
		}
		m.mu.Lock()
		if in.AutoCheck != nil {
			m.settings.AutoCheck = *in.AutoCheck
		}
		if in.AutoDownload != nil {
			m.settings.AutoDownload = *in.AutoDownload
		}
		if saveJSON(m.dir, desktopSettingsFileName, m.settings) != nil {
			m.mu.Unlock()
			problem(w, 500, "无法保存更新设置")
			return
		}
		pending := m.reconcileLocked()
		auto := m.settings.AutoDownload
		m.mu.Unlock()
		if pending != nil && auto {
			m.startDownload(*pending)
		}
		m.poke()
	case "/v1/desktop/download":
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		start, err := dec.Token()
		if err != nil || start != json.Delim('{') {
			problem(w, 400, "请求格式错误")
			return
		}
		var requested string
		if dec.More() {
			key, e := dec.Token()
			if e != nil || key != "Version" || dec.Decode(&requested) != nil || !rel.ValidVersion(requested) {
				problem(w, 400, "请指定有效的客户端版本")
				return
			}
		}
		if end, e := dec.Token(); e != nil || end != json.Delim('}') || dec.Decode(&struct{}{}) != io.EOF {
			problem(w, 400, "请求格式错误")
			return
		}
		m.mu.Lock()
		m.reconcileLocked()
		var chosen *rel.Candidate
		if m.pending != nil && (requested == "" || requested == m.pending.Version) {
			cc := *m.pending
			chosen = &cc
		} else if requested != "" {
			if c, ok := m.discovered[requested]; ok && m.compatible(c.MinFnOS) {
				cc := c
				chosen = &cc
			}
		}
		m.mu.Unlock()
		if chosen == nil {
			problem(w, 409, "当前没有可缓存的兼容新版本")
			return
		}
		m.startDownload(*chosen)
	default:
		problem(w, 404, "未知更新操作")
		return
	}
	m.mu.Lock()
	view := m.statusLocked(admin)
	m.mu.Unlock()
	jsonReply(w, view)
}

// 供 portal 与旧下载入口使用的视图类型。
type desktopVersionView struct {
	Version      string
	Name         string
	Size         int64
	SHA256       string
	MinFnOS      string
	Notes        string
	GitHubURL    string
	Source       string
	Builtin      bool
	Compatible   bool
	Cached       bool
	Downloadable bool
	Requirement  string `json:",omitempty"`
}

type desktopStatusView struct {
	ServerVersion    string
	BuiltinVersion   string
	Recommended      desktopVersionView
	History          []desktopVersionView
	UpdateAvailable  bool
	PendingVersion   string
	LatestVersion    string
	LatestMinFnOS    string
	LatestNotes      string
	LatestSHA256     string
	LatestSize       int64
	LatestGitHubURL  string
	LatestCompatible bool
	Requirement      string `json:",omitempty"`
	Checking         bool
	Downloading      bool
	DownloadVersion  string
	Downloaded       int64
	DownloadSize     int64
	LastCheck        int64
	LastAttempt      int64
	LastError        string `json:",omitempty"`
	AutoCheck        bool
	AutoDownload     bool
	Admin            bool
	SignatureNote    string
}

var _ = link.GatewayBase

// serveDesktopHelper 在独立网关中按推荐版本、已验证缓存和内置包提供下载，保持旧 /v1/helpers 形状。
func (g *Gateway) serveDesktopHelper(w http.ResponseWriter, r *http.Request, path string) {
	m := g.desktop
	if path == "/v1/helpers" {
		index, ok := m.oldHelperIndex()
		if !ok {
			problem(w, 503, "本次部署未包含桌面助手，请检查应用安装包。")
			return
		}
		jsonReply(w, index)
		return
	}
	name := strings.TrimPrefix(path, "/v1/helpers/")
	if name == path || name == "" || strings.ContainsAny(name, "/\\") {
		http.NotFound(w, r)
		return
	}
	pkg, version, ok := m.resolvePackage(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !g.serveHelperFile(w, r, pkg, version, m) {
		if version != "" {
			m.invalidateCached(version)
			problem(w, 503, "该版本的本地缓存未通过校验，请刷新页面后重新选择下载渠道。")
			return
		}
		problem(w, 503, "安装文件发生变化，请重新加载应用。")
	}
}

func (g *Gateway) serveHelperFile(w http.ResponseWriter, r *http.Request, pkg helperPackage, version string, m *desktopManager) bool {
	f, e := os.Open(pkg.file)
	if e != nil {
		return false
	}
	stat, e := f.Stat()
	if e != nil || pkg.info == nil || !os.SameFile(stat, pkg.info) || stat.Size() != pkg.Size || !stat.ModTime().Equal(pkg.info.ModTime()) {
		f.Close()
		return false
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+pkg.Name+"\"")
	w.Header().Set("ETag", "\""+pkg.SHA256+"\"")
	if version != "" {
		m.acquire(version)
	}
	// 先关闭文件句柄再释放占用计数，确保 Windows 上随后进行的清理能够删除文件。
	defer func() {
		f.Close()
		if version != "" {
			m.release(version)
		}
	}()
	http.ServeContent(w, r, pkg.Name, stat.ModTime(), f)
	return true
}
