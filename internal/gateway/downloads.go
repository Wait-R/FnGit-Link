package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// BuiltinClientRelease 是随 FPK 内置的 Windows 客户端版本，构建时由 ldflags 注入。
// 它与飞牛服务端版本、GitHub 订阅得到的推荐客户端版本相互独立。
var BuiltinClientRelease = ""

var helperVersionPattern = regexp.MustCompile(`^[0-9]{1,4}([.][0-9]{1,4}){2}(-[0-9]{1,4})?$`)

type helperPackage struct {
	Platform, Name, SHA256 string
	Size                   int64
	file                   string
	info                   os.FileInfo
}
type downloads struct {
	Version  string
	Packages []helperPackage
}

// Only the two binaries from the application's own build are offered. This
// directory is independent of user repositories and per-account settings.
func (g *Gateway) LoadHelpers(dir, version string) error {
	if !helperVersionPattern.MatchString(version) {
		return errors.New("invalid helper version")
	}
	index := downloads{Version: version}
	type binary struct{ platform, file, name string }
	specs := []binary{
		{"windows-x64", "FnGit-Link.exe", "FnGit-Link-" + version + "-windows-x64.exe"},
		{"linux-amd64", "fngit-link-linux-amd64", "fngit-link-" + version + "-linux-amd64"},
	}
	if g.ports != nil {
		specs = []binary{{"windows-x64", "FnGateway.exe", "FnGateway-" + version + "-windows-x64.exe"}}
	}
	for _, spec := range specs {
		path := filepath.Join(dir, spec.file)
		stat, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if !stat.Mode().IsRegular() || stat.Size() == 0 || stat.Size() > 128<<20 {
			return errors.New("invalid desktop helper")
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		h := sha256.New()
		n, e := io.Copy(h, f)
		f.Close()
		if e != nil || n != stat.Size() {
			return errors.New("incomplete desktop helper")
		}
		index.Packages = append(index.Packages, helperPackage{Platform: spec.platform, Name: spec.name, SHA256: hex.EncodeToString(h.Sum(nil)), Size: n, file: path, info: stat})
	}
	g.helpersMu.Lock()
	g.helpers = index
	g.helpersMu.Unlock()
	return nil
}

// helperSnapshot 返回不可变下载索引副本，读取时不持有网关全局锁。
func (g *Gateway) helperSnapshot() downloads {
	g.helpersMu.RLock()
	defer g.helpersMu.RUnlock()
	out := g.helpers
	out.Packages = append([]helperPackage(nil), g.helpers.Packages...)
	return out
}

// SetServerRelease 记录实际安装的飞牛端版本，用于诊断、界面显示与兼容性判断。
func (g *Gateway) SetServerRelease(version string) {
	if !helperVersionPattern.MatchString(version) {
		return
	}
	g.mu.Lock()
	g.serverVersion = version
	g.mu.Unlock()
}

// releaseVersion 在独立网关中返回飞牛端版本；旧版 FnGit Link 保持原有含义。
func (g *Gateway) releaseVersion() string {
	g.mu.Lock()
	server := g.serverVersion
	g.mu.Unlock()
	if g.ports != nil && server != "" {
		return server
	}
	return g.helperSnapshot().Version
}

func (g *Gateway) serveHelpers(w http.ResponseWriter, r *http.Request, path string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		problem(w, 405, "仅支持下载")
		return
	}
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if g.ports != nil && g.desktop != nil {
		g.serveDesktopHelper(w, r, path)
		return
	}
	index := g.helperSnapshot()
	if len(index.Packages) == 0 {
		problem(w, 503, "本次部署未包含桌面助手，请检查应用安装包。")
		return
	}
	if path == "/v1/helpers" {
		jsonReply(w, index)
		return
	}
	for _, pkg := range index.Packages {
		if strings.TrimPrefix(path, "/v1/helpers/") != pkg.Name {
			continue
		}
		f, e := os.Open(pkg.file)
		if e != nil {
			problem(w, 503, "助手暂不可用")
			return
		}
		defer f.Close()
		stat, e := f.Stat()
		if e != nil || !os.SameFile(stat, pkg.info) || stat.Size() != pkg.Size || !stat.ModTime().Equal(pkg.info.ModTime()) {
			problem(w, 503, "安装文件发生变化，请重新加载应用。")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+pkg.Name+"\"")
		w.Header().Set("ETag", "\""+pkg.SHA256+"\"")
		http.ServeContent(w, r, pkg.Name, stat.ModTime(), f)
		return
	}
	http.NotFound(w, r)
}
