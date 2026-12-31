package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"fngitlink/internal/release"
)

// UpdateSettings 是 Windows 客户端自更新的用户偏好。字段名即 JSON 名，桌面端按同名属性读写。
type UpdateSettings struct {
	AutoCheck     bool
	AutoDownload  bool
	AutoInstall   bool
	StableOnly    bool
	DelayOnActive bool
}

func defaultUpdateSettings() UpdateSettings {
	return UpdateSettings{AutoCheck: true, AutoDownload: true, AutoInstall: false, StableOnly: true, DelayOnActive: true}
}

// UpdateInstallResult 由桌面替换程序写入 {updateDir}/result.json，JSON 键固定为小写。
type UpdateInstallResult struct {
	Version    string `json:"version"`
	OK         bool   `json:"ok"`
	RolledBack bool   `json:"rolledBack"`
	Message    string `json:"message"`
	Time       int64  `json:"time"`
}

// UpdateStatus 是 /api 返回给桌面端的更新快照。字段名即 JSON 名。
type UpdateStatus struct {
	Handoff           bool `json:",omitempty"`
	Enabled           bool
	CurrentVersion    string
	HasUpdate         bool
	Ready             bool
	Checking          bool
	Downloading       bool
	Phase             string
	LatestVersion     string
	LatestMinFnOS     string
	Requirement       string
	Notes             string
	Size              int64
	SHA256            string
	GitHubURL         string
	Downloaded        int64
	StagedPath        string
	ActiveConnections int64
	LastCheck         int64
	LastAttempt       int64
	LastError         string
	Settings          UpdateSettings
	InstallResult     *UpdateInstallResult `json:",omitempty"`
}

const (
	updateCheckTimeout       = 20 * time.Second
	updateMaxSettings        = 64 << 10
	updateMaxState           = 8 << 20
	updateMaxResult          = 64 << 10
	updateStateFile          = "state.json"
	updateSettingsFile       = "settings.json"
	updateResultFile         = "result.json"
	updateStagedRoot         = "staged"
	updateMaxCandidates      = release.MaxReleases
	updateErrRateLimit       = "GitHub 请求受限，请稍后重试"
	updateErrCheckTimeout    = "检查更新超时，请稍后重试"
	updateErrCheckCancel     = "检查更新已取消"
	updateErrCheck           = "检查更新失败，请检查网络后重试"
	updateErrDownloadNet     = "下载更新失败，请检查网络后重试"
	updateErrDownloadSize    = "更新安装包大小不符，请重新下载"
	updateErrDownloadDigest  = "更新安装包摘要校验失败，请重新下载"
	updateErrDownloadPE      = "更新安装包不是有效的 Windows x64 程序"
	updateErrDownloadCancel  = "下载已取消，请重试"
	updateErrDownloadTimeout = "下载超时，请重试"
	updateErrManifest        = "更新清单校验失败，请重新下载"
	updateErrStorage         = "无法保存或读取本地更新文件，请检查磁盘权限"
	updateErrPrepare         = "本地更新安装包校验失败，请重新下载"
	updateErrMissing         = "本地更新安装包已丢失，请重新下载"
)

// updateState 是 {updateDir}/state.json 的持久化内容，不包含网络客户端或临时进度。
type updateState struct {
	LastCheck         int64
	LastAttempt       int64
	ETag              string
	IncludePrerelease bool
	ChannelsRecorded  bool
	LastError         string              `json:",omitempty"`
	Candidates        []release.Candidate `json:",omitempty"`
}

type updateManager struct {
	c          *Client
	dir        string
	src        *release.Source
	verifier   release.Verifier
	current    string
	enabled    bool
	now        func() time.Time
	life       context.Context
	lifeCancel context.CancelFunc

	mu       sync.Mutex
	closed   bool
	wg       sync.WaitGroup
	settings UpdateSettings

	etag           string
	etagPrerelease bool
	server         string
	requirement    string
	candidates     []release.Candidate
	lastCheck      int64
	lastAttempt    int64
	lastError      string
	phase          string
	hasUpdate      bool
	latest         release.Candidate
	ready          bool
	stagedVersion  string
	stagedManifest release.Manifest
	stagedPath     string
	downloaded     int64
	checking       bool
	downloading    bool
	checkCancel    context.CancelFunc
	downloadCancel context.CancelFunc
	installResult  *UpdateInstallResult
}

func defaultPhase(enabled, hasUpdate, ready bool, stagedVersion, latestVersion string, lastCheck int64, lastError string) string {
	if !enabled {
		return "disabled"
	}
	if lastError != "" {
		return "failed"
	}
	if hasUpdate {
		if ready && stagedVersion == latestVersion {
			return "ready"
		}
		return "available"
	}
	if lastCheck > 0 {
		return "upToDate"
	}
	if ready {
		return "ready"
	}
	return "idle"
}

func newUpdateManager(c *Client, dir string, src *release.Source, verifier release.Verifier, current string, now func() time.Time) *updateManager {
	if now == nil {
		now = time.Now
	}
	if src == nil {
		src = release.DefaultSource()
	}
	life, cancel := context.WithCancel(context.Background())
	m := &updateManager{c: c, dir: dir, src: src, verifier: verifier, current: current, enabled: release.ValidVersion(current), now: now, life: life, lifeCancel: cancel, phase: "idle"}
	m.settings = loadUpdateSettings(filepath.Join(dir, updateSettingsFile))
	m.installResult = readInstallResult(dir)
	st := loadUpdateState(dir)
	m.etag, m.etagPrerelease = st.ETag, st.IncludePrerelease
	m.lastCheck, m.lastAttempt, m.lastError = st.LastCheck, st.LastAttempt, st.LastError
	// 旧状态没有逐项渠道标识，允许过预发布的列表须重新发现。
	if !st.ChannelsRecorded && st.IncludePrerelease {
		st.Candidates = nil
		m.etag = ""
	}
	m.candidates = normalizeStoredCandidates(st.Candidates, src)
	if len(m.candidates) != len(st.Candidates) {
		m.etag = ""
	}
	if m.enabled {
		m.applySelectionLocked()
		m.loadStagedLocked()
	}
	m.phase = defaultPhase(m.enabled, m.hasUpdate, m.selectedReadyLocked(), m.stagedVersion, m.latest.Version, m.lastCheck, m.lastError)
	return m
}

func loadUpdateSettings(path string) UpdateSettings {
	def := defaultUpdateSettings()
	data, err := readLimitedFile(path, updateMaxSettings)
	if err != nil {
		return def
	}
	// 旧配置缺失的字段保留保护性默认值，显式关闭的选项按原值处理。
	s := def
	if json.Unmarshal(data, &s) != nil {
		return def
	}
	return s
}

func loadUpdateState(dir string) updateState {
	data, err := readLimitedFile(filepath.Join(dir, updateStateFile), updateMaxState)
	if err != nil {
		return updateState{}
	}
	var st updateState
	if json.Unmarshal(data, &st) != nil {
		return updateState{}
	}
	if st.LastCheck < 0 {
		st.LastCheck = 0
	}
	if st.LastAttempt < 0 {
		st.LastAttempt = 0
	}
	if len(st.ETag) > 512 || strings.ContainsAny(st.ETag, "\r\n\x00") {
		st.ETag = ""
	}
	if len(st.LastError) > 512 {
		st.LastError = ""
	}
	return st
}

func readLimitedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("文件超过大小限制")
	}
	return data, nil
}

func readInstallResult(dir string) *UpdateInstallResult {
	data, err := readLimitedFile(filepath.Join(dir, updateResultFile), updateMaxResult)
	if err != nil {
		return nil
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var r UpdateInstallResult
	if json.Unmarshal(data, &r) != nil {
		return nil
	}
	return &r
}

func validStoredCandidate(cand release.Candidate, src *release.Source) bool {
	if !release.ValidVersion(cand.Version) || cand.Tag != release.Tag(cand.Version) {
		return false
	}
	if len(cand.PublishedAt) > 64 || len(cand.Notes) > release.MaxNotes {
		return false
	}
	raw, err := json.Marshal(cand.Manifest)
	if err != nil {
		return false
	}
	m, err := release.ValidateManifest(raw, cand.Version)
	if err != nil || m != cand.Manifest {
		return false
	}
	if src == nil || cand.GitHubURL != src.AssetURL(cand.Version, release.FileName(cand.Version)) {
		return false
	}
	return true
}

func normalizeStoredCandidates(list []release.Candidate, src *release.Source) []release.Candidate {
	seen := map[string]bool{}
	out := make([]release.Candidate, 0, len(list))
	for _, cand := range list {
		if len(out) >= updateMaxCandidates {
			break
		}
		if seen[cand.Version] || !validStoredCandidate(cand, src) {
			continue
		}
		seen[cand.Version] = true
		out = append(out, cand)
	}
	slices.SortFunc(out, func(a, b release.Candidate) int { return release.Compare(b.Version, a.Version) })
	return out
}

func (m *updateManager) stagedDir(version string) string {
	return filepath.Join(m.dir, updateStagedRoot, version)
}

func (m *updateManager) verifyStagedDir(version string) (release.Manifest, string, error) {
	if !release.ValidVersion(version) {
		return release.Manifest{}, "", errors.New("版本无效")
	}
	dir := m.stagedDir(version)
	raw, err := readLimitedFile(filepath.Join(dir, "update.json"), release.MaxManifestSize)
	if err != nil {
		return release.Manifest{}, "", err
	}
	sig, err := readLimitedFile(filepath.Join(dir, "update.json.sig"), release.MaxSignature)
	if err != nil {
		return release.Manifest{}, "", err
	}
	manifest, err := m.verifier.VerifyManifest(raw, string(sig), version)
	if err != nil {
		return release.Manifest{}, "", err
	}
	path := filepath.Join(dir, release.FileName(version))
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() != manifest.Size {
		return release.Manifest{}, "", errors.New("安装包缺失或大小不符")
	}
	data, err := readLimitedFile(path, manifest.Size)
	if err != nil || int64(len(data)) != manifest.Size {
		return release.Manifest{}, "", errors.New("安装包读取失败")
	}
	if release.Digest(data) != manifest.SHA256 {
		return release.Manifest{}, "", errors.New("安装包摘要不符")
	}
	if err := release.CheckPEAmd64(data); err != nil {
		return release.Manifest{}, "", err
	}
	return manifest, path, nil
}

func (m *updateManager) loadStagedLocked() {
	root := filepath.Join(m.dir, updateStagedRoot)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		version := entry.Name()
		if !entry.IsDir() || !release.ValidVersion(version) {
			continue
		}
		dir := filepath.Join(root, version)
		// 只清理专用目录中超过七天的旧包和残片，不递归删除其他实例或用户文件。
		name := release.FileName(version)
		selected := m.hasUpdate && version == m.latest.Version
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			n := f.Name()
			if !f.Type().IsRegular() {
				continue
			}
			part := n == name+".part" || strings.HasPrefix(n, name+".part-")
			if !part && (selected || n != name && n != "update.json" && n != "update.json.sig") {
				continue
			}
			if info, e := f.Info(); e == nil && info.ModTime().Before(time.Now().Add(-7*24*time.Hour)) {
				_ = os.Remove(filepath.Join(dir, n))
			}
		}
		if !selected {
			_ = os.Remove(dir)
			continue
		}
		manifest, path, err := m.verifyStagedDir(version)
		if err != nil {
			_ = os.Remove(filepath.Join(dir, name))
			continue
		}
		if manifest == m.latest.Manifest {
			m.ready = true
			m.stagedVersion = version
			m.stagedManifest = manifest
			m.stagedPath = path
			m.downloaded = manifest.Size
		}
	}
}

// 版本只属于当前配对。离线时仅推荐与 0.3.0 基线兼容的版本。
func (c *Client) setUpdateServer(h http.Header) {
	m := c.update.Load()
	if m == nil {
		return
	}
	version := ""
	if len(h.Values("X-FnGit-Version")) == 1 && release.ValidVersion(h.Get("X-FnGit-Version")) {
		version = h.Get("X-FnGit-Version")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server == version {
		return
	}
	m.server = version
	m.applySelectionLocked()
	if !m.checking && !m.downloading {
		m.phase = m.settledPhaseLocked()
	}
	if version != "" && m.settings.AutoCheck && m.shouldAutoDownloadLocked() {
		m.beginDownloadLocked()
	}
}

// 已验签的暂存文件本身不能证明发布渠道，不允许凭暂存目录重建候选。
func (m *updateManager) applySelectionLocked() {
	m.hasUpdate = false
	m.requirement = ""
	m.latest = release.Candidate{}
	if !m.enabled {
		return
	}
	server := m.server
	if server == "" {
		server = "0.3.0"
	}
	for _, cand := range m.candidates {
		if (m.settings.StableOnly && cand.Prerelease) || release.Compare(cand.Version, m.current) <= 0 {
			continue
		}
		if release.Compare(cand.MinFnOS, server) > 0 {
			if m.requirement == "" {
				m.requirement = "客户端 " + cand.Version + " 需要飞牛端 " + cand.MinFnOS + " 或更高版本"
				if m.server == "" {
					m.requirement += "，请连接飞牛确认版本"
				}
			}
			continue
		}
		m.latest = cand
		m.hasUpdate = true
		return
	}
}

func (m *updateManager) selectedReadyLocked() bool {
	return m.ready && m.hasUpdate && m.stagedVersion == m.latest.Version && m.stagedManifest == m.latest.Manifest
}

func (m *updateManager) settledPhaseLocked() string {
	return defaultPhase(m.enabled, m.hasUpdate, m.selectedReadyLocked(), m.stagedVersion, m.latest.Version, m.lastCheck, "")
}

func (m *updateManager) shouldAutoDownloadLocked() bool {
	return m.enabled && !m.closed && m.settings.AutoDownload && m.hasUpdate && !m.downloading && !m.selectedReadyLocked()
}

func (m *updateManager) stateLocked() updateState {
	st := updateState{ChannelsRecorded: true, LastCheck: m.lastCheck, LastAttempt: m.lastAttempt, ETag: m.etag, IncludePrerelease: m.etagPrerelease, LastError: m.lastError}
	if len(m.candidates) > 0 {
		st.Candidates = append([]release.Candidate(nil), m.candidates...)
	}
	return st
}

func (m *updateManager) saveStateLocked() {
	_ = saveLocal(filepath.Join(m.dir, updateStateFile), m.stateLocked())
}

func (m *updateManager) snapshot() *UpdateStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := &UpdateStatus{
		Enabled: m.enabled, CurrentVersion: m.current, HasUpdate: m.hasUpdate, Ready: m.selectedReadyLocked(), Requirement: m.requirement,
		Checking: m.checking, Downloading: m.downloading, Phase: m.phase,
		Downloaded: m.downloaded, LastCheck: m.lastCheck, LastAttempt: m.lastAttempt, LastError: m.lastError, Settings: m.settings,
	}
	if m.hasUpdate {
		st.LatestVersion = m.latest.Version
		st.LatestMinFnOS = m.latest.MinFnOS
		st.Notes = m.latest.Notes
		st.Size = m.latest.Size
		st.SHA256 = m.latest.SHA256
		st.GitHubURL = m.latest.GitHubURL
	}
	if st.Ready {
		st.StagedPath = m.stagedPath
		st.Downloaded = m.stagedManifest.Size
	} else if !m.downloading {
		st.Downloaded = 0
	}
	if m.c != nil {
		st.ActiveConnections = m.c.active.Load()
	}
	if m.installResult != nil {
		copyResult := *m.installResult
		st.InstallResult = &copyResult
	}
	if !m.enabled {
		st.Phase = "disabled"
	} else if m.checking {
		st.Phase = "checking"
	} else if m.downloading {
		st.Phase = "downloading"
	}
	return st
}

func (m *updateManager) refreshSnapshot() {
	result := readInstallResult(m.dir)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.installResult = result
	if !m.ready {
		return
	}
	if m.stagedVersion == "" || m.stagedPath == "" || !m.stagedPresentLocked() {
		m.ready = false
		m.stagedVersion = ""
		m.stagedManifest = release.Manifest{}
		m.stagedPath = ""
		m.downloaded = 0
		if m.lastError == "" {
			m.lastError = updateErrMissing
		}
		if !m.checking && !m.downloading {
			m.phase = m.settledPhaseLocked()
		}
		m.saveStateLocked()
	}
}

func (m *updateManager) stagedPresentLocked() bool {
	info, err := os.Stat(m.stagedPath)
	if err != nil || info.IsDir() || info.Size() != m.stagedManifest.Size {
		return false
	}
	dir := m.stagedDir(m.stagedVersion)
	for _, name := range []string{"update.json", "update.json.sig"} {
		entry, err := os.Stat(filepath.Join(dir, name))
		if err != nil || entry.IsDir() || entry.Size() == 0 {
			return false
		}
	}
	return true
}

func (m *updateManager) triggerCheck() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled || m.closed {
		return
	}
	m.lastAttempt = m.now().Unix()
	if m.checking {
		m.saveStateLocked()
		return
	}
	m.checking = true
	m.phase = "checking"
	ctx, cancel := context.WithTimeout(m.life, updateCheckTimeout)
	m.checkCancel = cancel
	m.saveStateLocked()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.runCheck(ctx)
	}()
}

func updateCheckFailure(err error, ctx context.Context) string {
	var rate *release.RateLimitError
	if errors.As(err, &rate) {
		return updateErrRateLimit
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return updateErrCheckTimeout
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return updateErrCheckCancel
	}
	return updateErrCheck
}

func (m *updateManager) runCheck(ctx context.Context) {
	m.mu.Lock()
	src, verifier := m.src, m.verifier
	include := !m.settings.StableOnly
	opts := release.DiscoverOptions{IncludePrerelease: include, MaxCandidates: updateMaxCandidates}
	if m.etag != "" && m.etagPrerelease == include {
		opts.ETag = m.etag
	}
	m.mu.Unlock()
	res, err := release.Discover(ctx, src, verifier, opts)
	if err == nil && res.NotModified && opts.ETag != "" {
		m.mu.Lock()
		known := len(m.candidates)
		m.mu.Unlock()
		if known == 0 {
			opts.ETag = ""
			res, err = release.Discover(ctx, src, verifier, opts)
		}
	}
	now := m.now().Unix()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checking = false
	m.checkCancel = nil
	if err != nil {
		m.lastError = updateCheckFailure(err, ctx)
		m.phase = "failed"
		m.saveStateLocked()
		return
	}
	m.lastCheck = now
	m.lastError = ""
	if res.NotModified {
		if opts.ETag != "" {
			m.etag = opts.ETag
		}
		m.etagPrerelease = include
	} else {
		cands := normalizeStoredCandidates(res.Candidates, src)
		m.candidates = cands
		if res.Warnings > 0 || len(cands) != len(res.Candidates) || res.ETag == "" {
			m.etag = ""
		} else {
			m.etag = res.ETag
		}
		m.etagPrerelease = include
	}
	m.applySelectionLocked()
	if m.shouldAutoDownloadLocked() {
		m.beginDownloadLocked()
		m.saveStateLocked()
		return
	}
	m.phase = m.settledPhaseLocked()
	m.saveStateLocked()
}

func (m *updateManager) triggerDownload() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled || m.closed || !m.hasUpdate || m.downloading {
		return
	}
	if m.selectedReadyLocked() {
		return
	}
	m.beginDownloadLocked()
}

func (m *updateManager) beginDownloadLocked() {
	target := m.latest
	ctx, cancel := context.WithCancel(m.life)
	m.downloading = true
	m.phase = "downloading"
	m.downloaded = 0
	m.downloadCancel = cancel
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		msg := m.download(ctx, target)
		m.finishDownload(target, msg)
	}()
}

type updateProgressWriter struct {
	m       *updateManager
	file    io.Writer
	hash    hash.Hash
	written int64
	limit   int64
}

func (w *updateProgressWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.limit-w.written {
		return 0, release.ErrTooLarge
	}
	n, err := w.file.Write(p)
	if n > 0 {
		_, _ = w.hash.Write(p[:n])
		w.written += int64(n)
		w.m.setDownloaded(w.written)
	}
	return n, err
}

func (m *updateManager) setDownloaded(n int64) {
	m.mu.Lock()
	if m.downloading {
		m.downloaded = n
	}
	m.mu.Unlock()
}

func downloadFailure(err error, ctx context.Context) string {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return updateErrDownloadCancel
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return updateErrDownloadTimeout
	}
	if errors.Is(err, release.ErrTooLarge) {
		return updateErrDownloadSize
	}
	return updateErrDownloadNet
}

func writeUpdateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (m *updateManager) download(ctx context.Context, target release.Candidate) string {
	version := target.Version
	// 离线启动时较高版本可能暂不可选。重新配对后先在后台复验原包，避免重复下载。
	if manifest, _, err := m.verifyStagedDir(version); err == nil && manifest == target.Manifest {
		if ctx.Err() != nil {
			return downloadFailure(ctx.Err(), ctx)
		}
		return ""
	}
	dir := m.stagedDir(version)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return updateErrStorage
	}
	finalPath := filepath.Join(dir, release.FileName(version))
	f, err := os.CreateTemp(dir, release.FileName(version)+".part-*")
	if err != nil {
		return updateErrStorage
	}
	partPath := f.Name()
	fail := func(msg string) string {
		_ = f.Close()
		_ = os.Remove(partPath)
		return msg
	}
	h := sha256.New()
	w := &updateProgressWriter{m: m, file: f, hash: h, limit: target.Size}
	n, err := m.src.Download(ctx, target.GitHubURL, target.Size, w)
	if err != nil {
		return fail(downloadFailure(err, ctx))
	}
	if ctx.Err() != nil {
		return fail(downloadFailure(ctx.Err(), ctx))
	}
	if n != target.Size || w.written != target.Size {
		return fail(updateErrDownloadSize)
	}
	if err := f.Sync(); err != nil {
		return fail(updateErrStorage)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(partPath)
		return updateErrStorage
	}
	if hex.EncodeToString(h.Sum(nil)) != target.SHA256 {
		_ = os.Remove(partPath)
		return updateErrDownloadDigest
	}
	data, err := os.ReadFile(partPath)
	if err != nil {
		_ = os.Remove(partPath)
		return updateErrStorage
	}
	if int64(len(data)) != target.Size {
		_ = os.Remove(partPath)
		return updateErrDownloadSize
	}
	if err := release.CheckPEAmd64(data); err != nil {
		_ = os.Remove(partPath)
		return updateErrDownloadPE
	}
	if ctx.Err() != nil {
		_ = os.Remove(partPath)
		return downloadFailure(ctx.Err(), ctx)
	}
	raw, err := m.src.Fetch(ctx, m.src.AssetURL(version, "update.json"), release.MaxManifestSize)
	if err != nil {
		_ = os.Remove(partPath)
		return downloadFailure(err, ctx)
	}
	sig, err := m.src.Fetch(ctx, m.src.AssetURL(version, "update.json.sig"), release.MaxSignature)
	if err != nil {
		_ = os.Remove(partPath)
		return downloadFailure(err, ctx)
	}
	manifest, err := m.verifier.VerifyManifest(raw, string(sig), version)
	if err != nil || manifest != target.Manifest {
		_ = os.Remove(partPath)
		return updateErrManifest
	}
	if ctx.Err() != nil {
		_ = os.Remove(partPath)
		return downloadFailure(ctx.Err(), ctx)
	}
	if err := writeUpdateFile(filepath.Join(dir, "update.json"), raw); err != nil {
		_ = os.Remove(partPath)
		return updateErrStorage
	}
	if err := writeUpdateFile(filepath.Join(dir, "update.json.sig"), sig); err != nil {
		_ = os.Remove(partPath)
		return updateErrStorage
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return updateErrStorage
	}
	return ""
}

func (m *updateManager) finishDownload(target release.Candidate, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.downloading = false
	m.downloadCancel = nil
	if msg != "" {
		m.lastError = msg
		m.phase = "failed"
		if m.ready {
			m.downloaded = m.stagedManifest.Size
		} else {
			m.downloaded = 0
		}
		m.saveStateLocked()
		return
	}
	m.ready = true
	m.stagedVersion = target.Version
	m.stagedManifest = target.Manifest
	m.stagedPath = filepath.Join(m.stagedDir(target.Version), release.FileName(target.Version))
	m.downloaded = target.Size
	m.lastError = ""
	m.phase = m.settledPhaseLocked()
	m.saveStateLocked()
	if m.shouldAutoDownloadLocked() {
		m.beginDownloadLocked()
	}
}

func (m *updateManager) prepare() {
	m.mu.Lock()
	if !m.enabled || m.closed || !m.ready || m.stagedVersion == "" {
		m.mu.Unlock()
		return
	}
	if !m.selectedReadyLocked() {
		m.ready = false
		m.stagedVersion = ""
		m.stagedManifest = release.Manifest{}
		m.stagedPath = ""
		m.downloaded = 0
		m.lastError = "本地更新安装包不是最新版本，请重新下载"
		if !m.checking && !m.downloading {
			m.phase = "failed"
		}
		m.saveStateLocked()
		m.mu.Unlock()
		return
	}
	version := m.stagedVersion
	m.mu.Unlock()
	manifest, path, err := m.verifyStagedDir(version)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stagedVersion != version {
		return
	}
	if err != nil || !m.hasUpdate || manifest != m.latest.Manifest {
		m.ready = false
		m.stagedVersion = ""
		m.stagedManifest = release.Manifest{}
		m.stagedPath = ""
		m.downloaded = 0
		m.lastError = updateErrPrepare
		if !m.checking && !m.downloading {
			m.phase = "failed"
		}
		m.saveStateLocked()
		return
	}
	m.ready = true
	m.stagedManifest = manifest
	m.stagedPath = path
	m.downloaded = manifest.Size
	m.lastError = ""
	if !m.checking && !m.downloading {
		m.phase = m.settledPhaseLocked()
	}
	m.saveStateLocked()
}

func (m *updateManager) setSettings(s UpdateSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := saveLocal(filepath.Join(m.dir, updateSettingsFile), s); err != nil {
		return err
	}
	old := m.settings
	m.settings = s
	if old.StableOnly != s.StableOnly {
		m.etag = ""
		m.applySelectionLocked()
		if !m.checking && !m.downloading {
			m.phase = m.settledPhaseLocked()
		}
		m.saveStateLocked()
	}
	if (!old.AutoDownload || old.StableOnly != s.StableOnly) && m.shouldAutoDownloadLocked() {
		m.beginDownloadLocked()
	}
	return nil
}

func (m *updateManager) close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		m.lifeCancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// SetUpdateStorage 启用自更新管理。只读取本地文件并校验已缓存安装包，不联网、不启动 goroutine。
func (c *Client) SetUpdateStorage(dir string) {
	c.setUpdateStorageWith(dir, release.DefaultSource(), release.DefaultVerifier(), gatewayRelease, time.Now)
}

func (c *Client) setUpdateStorageWith(dir string, src *release.Source, verifier release.Verifier, current string, now func() time.Time) *updateManager {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil
	}
	if old := c.update.Load(); old != nil {
		old.close()
	}
	m := newUpdateManager(c, dir, src, verifier, current, now)
	if m == nil {
		c.update.Store(nil)
		return nil
	}
	c.update.Store(m)
	return m
}

func (c *Client) closeUpdates() {
	if m := c.update.Load(); m != nil {
		m.close()
	}
}

func (c *Client) updateSnapshot() *UpdateStatus {
	if m := c.update.Load(); m != nil {
		return m.snapshot()
	}
	return nil
}

type installRequest struct {
	Generation       uint64
	Version, SHA256  string
	Force, Automatic bool
}

// 在同一临界区内检查活动数并暂停接入，避免复验文件期间新建的连接被中断。
// 启动替换器失败时由桌面主动解除，异常退出或请求丢失也不会长期阻塞接入。
func (c *Client) reserveInstall(m *updateManager, req *installRequest) (bool, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if req == nil || req.Generation != c.generation || m.closed || !m.selectedReadyLocked() ||
		req.Version != m.latest.Version || req.SHA256 != m.latest.SHA256 || m.checking || m.downloading ||
		(req.Automatic && (!m.settings.AutoInstall || req.Force)) {
		return false, errors.New("当前连接或更新信息已变化，请重新检查更新")
	}
	c.activityMu.Lock()
	defer c.activityMu.Unlock()
	if time.Now().Before(c.handoffUntil) {
		return false, errors.New("更新交接正在进行")
	}
	if m.settings.DelayOnActive && !req.Force && c.active.Load() > 0 {
		return false, nil
	}
	c.handoffUntil = time.Now().Add(30 * time.Second)
	return true, nil
}

func (c *Client) writeUpdateStatus(w http.ResponseWriter, reserved bool) {
	st := c.status()
	if st.Update != nil {
		st.Update.Handoff = reserved
	}
	if c.actions.TryLock() {
		c.forwardStatus(&st)
		c.actions.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Status
		Redirect string
	}{st, ""})
}

func (c *Client) updateAPI(w http.ResponseWriter, r *http.Request, action string, settings *UpdateSettings, install *installRequest) {
	m := c.update.Load()
	if m == nil {
		http.Error(w, "更新功能未启用", http.StatusServiceUnavailable)
		return
	}
	var reserved bool
	switch action {
	case "update-handoff":
		var err error
		if reserved, err = c.reserveInstall(m, install); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
	case "update-resume":
		c.activityMu.Lock()
		c.handoffUntil = time.Time{}
		c.activityMu.Unlock()
	case "update-status":
		m.refreshSnapshot()
	case "update-check":
		m.triggerCheck()
	case "update-download":
		m.triggerDownload()
	case "update-settings":
		if settings == nil {
			http.Error(w, "更新设置无效", http.StatusBadRequest)
			return
		}
		if err := m.setSettings(*settings); err != nil {
			http.Error(w, "无法保存更新设置", http.StatusInternalServerError)
			return
		}
	case "update-prepare":
		m.prepare()
	default:
		http.Error(w, "不支持的网关操作", http.StatusBadRequest)
		return
	}
	c.writeUpdateStatus(w, reserved)
}
