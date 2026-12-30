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
	if !regexp.MustCompile("^[0-9]+([.][0-9]+){2}(-[0-9]+)?$").MatchString(version) {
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
	g.helpers = index
	return nil
}

func (g *Gateway) serveHelpers(w http.ResponseWriter, r *http.Request, path string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		problem(w, 405, "仅支持下载")
		return
	}
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if len(g.helpers.Packages) == 0 {
		problem(w, 503, "本次部署未包含桌面助手，请检查应用安装包。")
		return
	}
	if path == "/v1/helpers" {
		jsonReply(w, g.helpers)
		return
	}
	for _, pkg := range g.helpers.Packages {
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
