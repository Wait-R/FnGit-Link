package client

import (
	"fmt"
	"fngitlink/internal/gateway"
	"fngitlink/internal/link"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitCompatibility(t *testing.T) {
	for _, name := range []string{"auto", "embedded", "sha256"} {
		t.Run(name, func(t *testing.T) {
			if _, e := exec.LookPath("git"); e != nil {
				t.Skip("Git not installed")
			}
			root := t.TempDir()
			g := gateway.New(root)
			if name == "embedded" {
				g = gateway.NewEmbedded(root)
			}
			t.Log(g.GitBackend())
			server := httptest.NewServer(g)
			t.Cleanup(server.Close)
			_, a := pair(t, server, "1000")
			_, b := pair(t, server, "1000")
			base := server.URL + link.Base
			create := func(endpoint, body string) string {
				req, e := http.NewRequest("POST", base+endpoint, strings.NewReader(body))
				must(t, e)
				req.Header.Set("Origin", server.URL)
				req.Header.Set("X-FnGit-Origin", server.URL)
				req.Header.Set("X-Trim-Userid", "1000")
				req.Header.Set("Content-Type", "application/json")
				res, e := http.DefaultClient.Do(req)
				must(t, e)
				defer res.Body.Close()
				raw, _ := io.ReadAll(res.Body)
				if res.StatusCode != 200 {
					t.Fatalf("create %d %s", res.StatusCode, raw)
				}
				return string(raw)
			}
			format := "sha1"
			if name == "sha256" {
				if g.GitBackend() != "Git Smart HTTP" {
					t.Skip("native Git required")
				}
				format = "sha256"
			}
			_ = create("/v1/repositories", `{"Action":"create","Name":"Code","Readme":true,"ObjectFormat":"`+format+`"}`)
			dir := t.TempDir()
			path := "/git/1000/Code.git"
			one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
			git := func(at string, args ...string) (string, error) {
				c := exec.Command("git", append([]string{"-c", "http.proxy=", "-c", "http.followRedirects=false", "-c", "credential.helper=", "-c", "user.name=Local Developer", "-c", "user.email=local@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)...)
				c.Dir = at
				c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=http", "NO_PROXY=127.0.0.1")
				data, e := c.CombinedOutput()
				return strings.TrimSpace(string(data)), e
			}
			run := func(at string, args ...string) string {
				t.Helper()
				o, e := git(at, args...)
				if e != nil {
					t.Fatalf("%v: %v %s", args, e, o)
				}
				return o
			}
			run(dir, "clone", "-q", a+path, "one")
			run(dir, "clone", "-q", b+path, "two")
			if got := run(one, "rev-parse", "--show-object-format"); got != format {
				t.Fatalf("wrong format %q", got)
			}
			run(one, "switch", "-c", "feature/demo")
			must(t, os.WriteFile(filepath.Join(one, "script.py"), []byte("print('hi')\n"), 0600))
			run(one, "add", ".")
			run(one, "commit", "-m", "Add Python")
			run(one, "push", "-u", "origin", "feature/demo")
			run(one, "tag", "v1.0")
			run(one, "tag", "-a", "v1.1", "-m", "Test notes")
			run(one, "push", "--tags")
			create("/v1/repository", `{"Action":"release","Name":"Code","Tag":"v1.1","Title":"Release v1.1","Notes":"Test notes"}`)
			run(two, "fetch", "--tags", "--prune")
			ref := run(one, "rev-parse", "HEAD")
			if run(two, "rev-parse", "v1.1^{}") != ref || run(two, "rev-parse", "v1.0") != ref {
				t.Fatal("different tag targets")
			}
			run(two, "merge", "--no-ff", "-m", "Merge feature", "origin/feature/demo")
			run(two, "push", "origin", "main")
			run(one, "switch", "main")
			run(one, "pull", "--ff-only")
			run(one, "commit", "--allow-empty", "-m", "A")
			run(one, "push")
			must(t, os.WriteFile(filepath.Join(two, "b.txt"), []byte("B\n"), 0600))
			run(two, "add", "b.txt")
			run(two, "commit", "-m", "B")
			if _, err := git(two, "push"); err == nil {
				t.Fatal("non-fast-forward push accepted")
			}
			run(two, "pull", "--rebase")
			run(two, "push")
			run(one, "fetch")
			run(one, "reset", "--hard", "origin/main")
			run(one, "revert", "--no-edit", "HEAD")
			run(one, "push")
			run(two, "fetch", "--prune")
			run(one, "push", "origin", "--delete", "feature/demo")
			run(one, "push", "origin", ":refs/tags/v1.0")
			run(two, "fetch", "--prune", "--prune-tags")
			if out := run(two, "ls-remote", "origin"); strings.Contains(out, "feature/demo") || strings.Contains(out, "tags/v1.0") {
				t.Fatal(out)
			}
			run(one, "branch", "lease-check")
			run(one, "push", "origin", "lease-check")
			run(one, "branch", "-f", "lease-check", "HEAD~1")
			run(one, "push", "--force-with-lease", "origin", "lease-check")
			run(one, "notes", "add", "-m", "Test note")
			run(one, "push", "origin", "refs/notes/commits")
			run(two, "fetch", "origin", "refs/notes/commits:refs/notes/commits")
			run(one, "fsck", "--full")
			run(two, "fsck", "--full")
			run(dir, "clone", "-q", "--mirror", b+path, "backup.git")
			run(filepath.Join(dir, "backup.git"), "fsck", "--full")
			t.Log("two clients: branches, merge, rebase, revert, non-FF rejection, force-with-lease, notes, tag push/fetch/delete, prune, fsck, mirror OK")
			for _, ver := range []int{0, 1, 2} {
				run(dir, "-c", fmt.Sprint("protocol.version=", ver), "ls-remote", "--symref", b+path)
			}
			advanced := func(op string, at string, args ...string) bool {
				out, e := git(at, args...)
				if e != nil || strings.Contains(out, "filtering not recognized") {
					t.Logf("%s unavailable: %.200s", op, out)
					if g.GitBackend() == "Git Smart HTTP" {
						t.Errorf("%s failed", op)
					}
					return false
				}
				t.Log(op, "OK")
				return true
			}
			if advanced("depth", dir, "clone", "-q", "--depth=1", b+path, "shallow") {
				wd := filepath.Join(dir, "shallow")
				if run(wd, "rev-parse", "--is-shallow-repository") != "true" {
					t.Error("not shallow")
				}
				advanced("unshallow", wd, "fetch", "--unshallow")
			}
			advanced("partial", dir, "clone", "-q", "--filter=blob:none", "--no-checkout", b+path, "filtered")
			advanced("atomic", one, "push", "--atomic", "origin", "HEAD:refs/heads/test/a", "HEAD:refs/heads/test/b")
		})
	}
}
