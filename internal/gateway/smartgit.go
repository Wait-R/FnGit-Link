package gateway

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Select once at startup. Never retry a failed write with a different
// backend. No repository content or request supplies an executable path.
func systemGit() string {
	candidates := []string{"/usr/bin/git", "/bin/git", "/usr/local/bin/git"}
	if runtime.GOOS == "windows" {
		candidates = []string{filepath.Join(os.Getenv("ProgramFiles"), "Git", "cmd", "git.exe")}
	}
	for _, exe := range candidates {
		if !filepath.IsAbs(exe) {
			continue
		}
		if _, e := os.Stat(exe); e != nil {
			continue
		}
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		version, e := exec.CommandContext(ctx, exe, "--version").Output()
		stop()
		if e == nil && strings.HasPrefix(string(version), "git version ") {
			return exe
		}
	}
	return ""
}

func (g *Gateway) GitBackend() string {
	if g.gitBin != "" {
		return "Git Smart HTTP"
	}
	return "go-git Smart HTTP"
}
func (g *Gateway) nativeGit(w http.ResponseWriter, r *http.Request, dir, route string, info repoInfo) {
	advertise := route == "/info/refs"
	service := strings.TrimPrefix(route, "/")
	if advertise {
		service = r.URL.Query().Get("service")
	}
	if service != "git-upload-pack" && service != "git-receive-pack" {
		http.Error(w, "Git Smart HTTP required", 400)
		return
	}
	if !advertise && r.Header.Get("Content-Type") != "application/x-"+service+"-request" {
		http.Error(w, "invalid Git request", 415)
		return
	}
	if r.ContentLength > 512<<20 {
		http.Error(w, "Git request too large", 413)
		return
	}
	version := r.Header.Get("Git-Protocol")
	if version != "version=1" && version != "version=2" {
		version = ""
	}
	if service == "git-receive-pack" {
		version = ""
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	flags := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "transfer.fsckObjects=true", "-c", "receive.denyDeleteCurrent=refuse", "-c", "receive.autogc=false", "-c", "gc.auto=0", "-c", "uploadpack.allowFilter=true", "-c", "protocol.allow=never", strings.TrimPrefix(service, "git-"), "--stateless-rpc"}
	if advertise {
		flags = append(flags, "--advertise-refs")
	}
	// The working directory is the already authorized, validated bare repo.
	if info.Protected && service == "git-receive-pack" {
		flags = append([]string{"-c", "receive.hideRefs=refs/heads/" + info.Default}, flags...)
	}
	cmd := exec.CommandContext(ctx, g.gitBin, append(flags, ".")...)
	cmd.Dir = dir
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "LC_ALL=C", "PATH=/usr/bin:/bin"}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"), "TEMP="+os.TempDir(), "TMP="+os.TempDir(), "PATH="+filepath.Dir(g.gitBin)+";"+filepath.Join(os.Getenv("SystemRoot"), "System32"))
	}
	if version != "" {
		cmd.Env = append(cmd.Env, "GIT_PROTOCOL="+version)
	}
	if !advertise {
		if r.ProtoMajor == 1 {
			_ = http.NewResponseController(w).EnableFullDuplex()
		}
		var input io.Reader = r.Body
		switch r.Header.Get("Content-Encoding") {
		case "", "identity":
		case "gzip":
			gz, e := gzip.NewReader(r.Body)
			if e != nil {
				http.Error(w, "invalid gzip", 400)
				return
			}
			defer gz.Close()
			input = gz
		default:
			http.Error(w, "unsupported content encoding", 415)
			return
		}
		cmd.Stdin = input
	}
	cmd.WaitDelay = 5 * time.Second
	out, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		http.Error(w, "Git service unavailable", 503)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if advertise {
		w.Header().Set("Content-Type", "application/x-"+service+"-advertisement")
		if version != "version=2" {
			header := "# service=" + service + "\n"
			fmt.Fprintf(w, "%04x%s0000", len(header)+4, header)
		}
	} else {
		w.Header().Set("Content-Type", "application/x-"+service+"-result")
	}
	// Keep sideband progress and negotiation responses streaming. If the
	// consumer goes away, stop the child and close its input before waiting.
	sent, copyErr := io.Copy(flushingWriter{w}, out)
	if copyErr != nil {
		cancel()
		_ = r.Body.Close()
	}
	waitErr := cmd.Wait()
	if waitErr != nil && sent == 0 && !advertise && ctx.Err() == nil {
		http.Error(w, "Git RPC failed", 502)
	}
}

type flushingWriter struct{ w http.ResponseWriter }

func (s flushingWriter) Write(p []byte) (int, error) {
	n, e := s.w.Write(p)
	if e == nil {
		if f, ok := s.w.(http.Flusher); ok {
			f.Flush()
		}
	}
	return n, e
}
