package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Asset 是 GitHub Releases 列表中的附件描述，只使用其中不可变的定位信息。
type Asset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type Release struct {
	TagName     string  `json:"tag_name"`
	Draft       bool    `json:"draft"`
	Prerelease  bool    `json:"prerelease"`
	PublishedAt string  `json:"published_at"`
	Body        string  `json:"body"`
	Assets      []Asset `json:"assets"`
}

// RateLimitError 表示 GitHub 限流或要求等待，调用方应退避后重试。
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string { return "GitHub 请求受限，请稍后重试" }

// ErrTooLarge 表示响应体超过允许上限。
var ErrTooLarge = errors.New("下载内容超过大小限制")

// Source 封装公开仓库的匿名 GitHub Releases 读取。生产构造必须只允许 HTTPS 与 GitHub 域名；
// 测试可改 APIBase、DownloadBase、AllowedHosts 和 AllowHTTP 指向本机模拟服务。
type Source struct {
	Client       *http.Client
	APIBase      string
	DownloadBase string
	AllowedHosts map[string]bool
	AllowHTTP    bool
	MaxPages     int
	PerPage      int
	UserAgent    string
	Now          func() time.Time
}

// DefaultSource 返回生产规则：匿名访问、不发送凭据、HTTPS、限制跳转与主机。
func DefaultSource() *Source {
	s := &Source{
		APIBase:      "https://api.github.com",
		DownloadBase: "https://github.com",
		AllowedHosts: map[string]bool{
			"github.com": true, "objects.githubusercontent.com": true, "release-assets.githubusercontent.com": true,
		},
		MaxPages: 5, PerPage: 30,
		UserAgent: "FnGateway-release-subscriber", Now: time.Now,
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyFromEnvironment
	transport.ResponseHeaderTimeout = 20 * time.Second
	transport.TLSHandshakeTimeout = 12 * time.Second
	s.Client = &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数超过限制")
			}
			if err := s.checkURL(req.URL); err != nil {
				return err
			}
			return nil
		},
	}
	return s
}

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Source) allowedHost(host string) bool {
	if host == "" {
		return false
	}
	if s.AllowedHosts != nil && s.AllowedHosts[host] {
		return true
	}
	base, err := url.Parse(s.APIBase)
	if err == nil && strings.EqualFold(base.Hostname(), host) {
		return true
	}
	base, err = url.Parse(s.DownloadBase)
	if err == nil && strings.EqualFold(base.Hostname(), host) {
		return true
	}
	return false
}

func (s *Source) checkURL(u *url.URL) error {
	if u == nil || u.User != nil || u.Host == "" {
		return errors.New("下载地址无效")
	}
	if u.Scheme != "https" && !(s.AllowHTTP && u.Scheme == "http") {
		return errors.New("下载地址必须使用 HTTPS")
	}
	if !s.allowedHost(strings.ToLower(u.Hostname())) {
		return errors.New("下载地址不在可信 GitHub 域名内")
	}
	return nil
}

// AssetURL 返回指定版本与附件的 GitHub 发布下载地址。
func (s *Source) AssetURL(version, asset string) string {
	return s.DownloadBase + "/" + Repository + "/releases/download/" + url.PathEscape(Tag(version)) + "/" + url.PathEscape(asset)
}

func (s *Source) checkDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("下载地址无效")
	}
	if err := s.checkURL(u); err != nil {
		return err
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return errors.New("下载地址不能包含参数或用户信息")
	}
	prefix := s.DownloadBase + "/" + Repository + "/releases/download/"
	if !strings.HasPrefix(raw, prefix) {
		return errors.New("下载地址不属于指定仓库的发布附件")
	}
	return nil
}

var nextPattern = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="next"`)

func (s *Source) nextLink(header, base string) string {
	m := nextPattern.FindStringSubmatch(header)
	if m == nil {
		return ""
	}
	u, err := url.Parse(m[1])
	if err != nil || s.checkURL(u) != nil {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil || !strings.EqualFold(u.Scheme, b.Scheme) || !strings.EqualFold(u.Host, b.Host) {
		return ""
	}
	return m[1]
}

func (s *Source) rateDelay(resp *http.Response) (time.Duration, bool) {
	now := s.now()
	if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil && sec >= 0 {
			d := time.Duration(sec) * time.Second
			if d < time.Second {
				d = time.Second
			}
			if d > time.Hour {
				d = time.Hour
			}
			return d, true
		}
		if t, err := http.ParseTime(raw); err == nil && t.After(now) {
			d := t.Sub(now)
			if d > time.Hour {
				d = time.Hour
			}
			return d, true
		}
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			d := time.Unix(reset, 0).Sub(now)
			if d < time.Second {
				d = time.Second
			}
			if d > time.Hour {
				d = time.Hour
			}
			return d, true
		}
		return 15 * time.Minute, true
	}
	return 0, false
}

// ListResult 包含 GitHub Releases 列表及首页 ETag。只有首页会用 ETag 条件请求，
// 304 表示列表未变化，调用方可沿用上次已验证的清单。
type ListResult struct {
	Releases    []Release
	ETag        string
	NotModified bool
}

func (s *Source) ListReleases(ctx context.Context, etag string) (ListResult, error) {
	if s.Client == nil || s.APIBase == "" {
		return ListResult{}, errors.New("发布源未配置")
	}
	maxPages := s.MaxPages
	if maxPages <= 0 {
		maxPages = 5
	}
	perPage := s.PerPage
	if perPage <= 0 || perPage > 100 {
		perPage = 30
	}
	next := s.APIBase + "/repos/" + Repository + "/releases?per_page=" + strconv.Itoa(perPage) + "&page=1"
	var out ListResult
	for page := 1; page <= maxPages && next != ""; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return ListResult{}, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", s.UserAgent)
		if page == 1 && etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		resp, err := s.Client.Do(req)
		if err != nil {
			return ListResult{}, fmt.Errorf("读取 GitHub Releases 失败: %w", err)
		}
		if page == 1 && resp.StatusCode == http.StatusNotModified {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return ListResult{ETag: etag, NotModified: true}, nil
		}
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			delay, limited := s.rateDelay(resp)
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if limited {
				return ListResult{}, &RateLimitError{RetryAfter: delay}
			}
			return ListResult{}, fmt.Errorf("读取 GitHub Releases 失败：HTTP %d", resp.StatusCode)
		}
		if resp.StatusCode != http.StatusOK {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return ListResult{}, fmt.Errorf("读取 GitHub Releases 失败：HTTP %d", resp.StatusCode)
		}
		if page == 1 {
			out.ETag = resp.Header.Get("ETag")
		}
		link := resp.Header.Get("Link")
		data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return ListResult{}, fmt.Errorf("读取 GitHub Releases 失败: %w", err)
		}
		var pageItems []Release
		if err := json.Unmarshal(data, &pageItems); err != nil {
			return ListResult{}, errors.New("GitHub Releases 返回格式无效")
		}
		for _, r := range pageItems {
			if len(out.Releases) >= MaxReleases {
				break
			}
			out.Releases = append(out.Releases, r)
		}
		if len(out.Releases) >= MaxReleases {
			break
		}
		next = s.nextLink(link, s.APIBase)
	}
	return out, nil
}

func (s *Source) openAsset(ctx context.Context, raw string, limit int64) (*http.Response, error) {
	if limit <= 0 {
		return nil, ErrTooLarge
	}
	if err := s.checkDownloadURL(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载发布附件失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("下载发布附件失败：HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		resp.Body.Close()
		return nil, ErrTooLarge
	}
	return resp, nil
}

// Fetch 读取有限的发布附件正文（清单、签名等小文件）。
func (s *Source) Fetch(ctx context.Context, raw string, limit int64) ([]byte, error) {
	resp, err := s.openAsset(ctx, raw, limit)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取发布附件失败: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}

// Download 流式写入安装包，限制字节数并返回读取字节数。调用方仍须校验 SHA-256。
func (s *Source) Download(ctx context.Context, raw string, limit int64, w io.Writer) (int64, error) {
	resp, err := s.openAsset(ctx, raw, limit)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return n, fmt.Errorf("下载发布附件失败: %w", err)
	}
	if n > limit {
		return n, ErrTooLarge
	}
	return n, nil
}

// SHA256File 返回内容的 SHA-256 摘要。
func SHA256File(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// CheckPEAmd64 核对 Windows PE 头及 x64 机器类型，不解析版本资源。
func CheckPEAmd64(data []byte) error {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return errors.New("安装包不是 Windows 可执行文件")
	}
	off := int(data[0x3c]) | int(data[0x3d])<<8 | int(data[0x3e])<<16 | int(data[0x3f])<<24
	if off < 0 || off+6 > len(data) || string(data[off:off+4]) != "PE\x00\x00" {
		return errors.New("安装包 PE 头无效")
	}
	machine := uint16(data[off+4]) | uint16(data[off+5])<<8
	if machine != 0x8664 {
		return errors.New("安装包不是 Windows x64 程序")
	}
	return nil
}

// Candidate 是通过 Release 标签、清单签名和语义校验的发布候选。
type Candidate struct {
	Manifest
	Tag         string
	PublishedAt string
	Prerelease  bool
	GitHubURL   string
	// RawManifest 与 Signature 是签名清单原始字节，供缓存到磁盘后重启复验；不参与 JSON 序列化。
	RawManifest []byte `json:"-"`
	Signature   string `json:"-"`
}

type DiscoverOptions struct {
	IncludePrerelease bool
	ETag              string
	MaxPages          int
	MaxCandidates     int
	// 飞牛只需要最高兼容版、最新版本及与内置文件相同的发布。
	ServerVersion  string
	BuiltinVersion string
}

type DiscoverResult struct {
	Candidates  []Candidate
	ETag        string
	NotModified bool
	Warnings    int
}

// Discover 读取 Releases 列表，仅保留以 gateway-windows-v 开头的正式发布，
// 逐一下载并验证签名清单；单个发布有问题只计入 Warnings，不影响其他候选或已缓存版本。
func Discover(ctx context.Context, src *Source, verifier Verifier, opt DiscoverOptions) (DiscoverResult, error) {
	base := *src
	if opt.MaxPages > 0 {
		base.MaxPages = opt.MaxPages
	}
	list, err := base.ListReleases(ctx, opt.ETag)
	if err != nil {
		return DiscoverResult{}, err
	}
	if list.NotModified {
		return DiscoverResult{ETag: list.ETag, NotModified: true}, nil
	}
	limit := opt.MaxCandidates
	if limit <= 0 {
		limit = MaxReleases
	}
	sort.SliceStable(list.Releases, func(i, j int) bool {
		a, _ := VersionFromTag(list.Releases[i].TagName)
		b, _ := VersionFromTag(list.Releases[j].TagName)
		return Compare(a, b) > 0
	})
	compatibleFound := false
	found := map[string]Candidate{}
	seen := map[string]bool{}
	warnings := 0
	for _, rel := range list.Releases {
		if rel.Draft || (rel.Prerelease && !opt.IncludePrerelease) {
			continue
		}
		version, ok := VersionFromTag(rel.TagName)
		if !ok || seen[version] || (compatibleFound && version != opt.BuiltinVersion) {
			continue
		}
		if len(found) >= limit && (opt.ServerVersion == "" || compatibleFound) {
			break
		}
		seen[version] = true
		assets := map[string]Asset{}
		duplicate := false
		for _, a := range rel.Assets {
			if a.Name == "" {
				continue
			}
			if _, exists := assets[a.Name]; exists {
				duplicate = true
				break
			}
			assets[a.Name] = a
		}
		manifestAsset, okManifest := assets["update.json"]
		sigAsset, okSig := assets["update.json.sig"]
		exeAsset, okExe := assets[FileName(version)]
		if duplicate || !okManifest || !okSig || !okExe {
			// 缺少必需附件的新发布可能仍在组装中，不计为错误。
			continue
		}
		if manifestAsset.Size <= 0 || manifestAsset.Size > MaxManifestSize || sigAsset.Size <= 0 || sigAsset.Size > MaxSignature || exeAsset.Size <= 0 || exeAsset.Size > MaxPackageSize {
			warnings++
			continue
		}
		manifestData, err := src.Fetch(ctx, manifestAsset.BrowserDownloadURL, MaxManifestSize)
		if err != nil {
			if ctx.Err() != nil {
				return DiscoverResult{}, ctx.Err()
			}
			warnings++
			continue
		}
		sigData, err := src.Fetch(ctx, sigAsset.BrowserDownloadURL, MaxSignature)
		if err != nil {
			if ctx.Err() != nil {
				return DiscoverResult{}, ctx.Err()
			}
			warnings++
			continue
		}
		manifest, err := verifier.VerifyManifest(manifestData, string(sigData), version)
		if err != nil || manifest.Size != exeAsset.Size || manifest.Version != version {
			warnings++
			continue
		}
		if ValidVersion(opt.ServerVersion) && Compare(opt.ServerVersion, manifest.MinFnOS) >= 0 {
			compatibleFound = true
		}
		found[version] = Candidate{Manifest: manifest, Prerelease: rel.Prerelease, Tag: rel.TagName, PublishedAt: rel.PublishedAt, GitHubURL: src.AssetURL(version, FileName(version)), RawManifest: append([]byte(nil), manifestData...), Signature: string(sigData)}
	}
	res := DiscoverResult{ETag: list.ETag, Warnings: warnings}
	for _, c := range found {
		res.Candidates = append(res.Candidates, c)
	}
	sortCandidates(res.Candidates)
	return res, nil
}

func sortCandidates(list []Candidate) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && Compare(list[j-1].Version, list[j].Version) < 0; j-- {
			list[j-1], list[j] = list[j], list[j-1]
		}
	}
}
