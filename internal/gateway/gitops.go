package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var revisionID = regexp.MustCompile("^([0-9a-f]{40}|[0-9a-f]{64})$")
var errConflict = errors.New("分支存在冲突或没有共同历史，请在本地处理后推送")

type limitedLog struct {
	bytes.Buffer
	limit int
}

func (l *limitedLog) Write(p []byte) (int, error) {
	if n := l.limit - l.Len(); n > 0 {
		l.Buffer.Write(p[:min(n, len(p))])
	}
	return len(p), nil
}
func (g *Gateway) gitCommand(ctx context.Context, dir string, env []string, args ...string) *exec.Cmd {
	flags := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "gc.auto=0", "-c", "commit.gpgsign=false", "-c", "transfer.fsckObjects=true", "-c", "protocol.allow=never", "-c", "http.followRedirects=false", "-c", "credential.helper="}
	cmd := exec.CommandContext(ctx, g.gitBin, append(flags, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "LC_ALL=C", "PATH=/usr/bin:/bin", "GIT_AUTHOR_NAME=FnGit Link", "GIT_AUTHOR_EMAIL=service@fngit.invalid", "GIT_COMMITTER_NAME=FnGit Link", "GIT_COMMITTER_EMAIL=service@fngit.invalid"}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"), "TMP="+os.TempDir(), "TEMP="+os.TempDir(), "PATH="+filepath.Dir(g.gitBin)+";"+filepath.Join(os.Getenv("SystemRoot"), "System32"))
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.WaitDelay = 4 * time.Second
	return cmd
}
func (g *Gateway) gitRun(ctx context.Context, dir string, env []string, stdin string, args ...string) (string, error) {
	if g.gitBin == "" {
		return "", errors.New("此操作需要 NAS 系统 Git")
	}
	cmd := g.gitCommand(ctx, dir, env, args...)
	cmd.Stdin = strings.NewReader(stdin)
	output := &limitedLog{limit: 2 << 20}
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if output.Len() >= output.limit {
		return "", errors.New("Git 输出超过上限")
	}
	return strings.TrimSpace(output.String()), err
}
func (g *Gateway) gitLocal(ctx context.Context, dir string, args ...string) (string, error) {
	return g.gitRun(ctx, dir, nil, "", args...)
}
func (g *Gateway) branchID(ctx context.Context, dir, branch string) string {
	if !branchOK(branch) {
		return ""
	}
	raw, e := g.gitLocal(ctx, dir, "show-ref", "--hash", "--verify", "refs/heads/"+branch)
	if e != nil || !revisionID.MatchString(raw) {
		return ""
	}
	return raw
}

// Create objects without checking untrusted files out on the server. The
// caller publishes the resulting commit with an expected-old-id check.
func (g *Gateway) mergeObjects(ctx context.Context, dir, base, head, title string) (string, error) {
	if !revisionID.MatchString(base) || !revisionID.MatchString(head) {
		return "", errConflict
	}
	if base == head {
		return base, nil
	}
	if _, err := g.gitLocal(ctx, dir, "merge-base", "--is-ancestor", base, head); err == nil {
		return head, nil
	}
	if _, err := g.gitLocal(ctx, dir, "merge-base", "--is-ancestor", head, base); err == nil {
		return base, nil
	}
	tree, e := g.gitLocal(ctx, dir, "merge-tree", "--write-tree", base, head)
	if e != nil || !revisionID.MatchString(tree) {
		return "", errConflict
	}
	result, e := g.gitRun(ctx, dir, nil, title+"\n", "commit-tree", tree, "-p", base, "-p", head)
	if e != nil || !revisionID.MatchString(result) {
		return "", errConflict
	}
	return result, nil
}
