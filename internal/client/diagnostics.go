package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fngitlink/internal/link"
)

// 只统计复用通道的字节数，不记录报文、远端地址或文件名。
type meter struct {
	io.ReadWriteCloser
	down, up atomic.Int64
}

func (m *meter) Read(p []byte) (int, error) {
	n, e := m.ReadWriteCloser.Read(p)
	m.down.Add(int64(n))
	return n, e
}
func (m *meter) Write(p []byte) (int, error) {
	n, e := m.ReadWriteCloser.Write(p)
	m.up.Add(int64(n))
	return n, e
}

var toolVersion = regexp.MustCompile(`^(?:git version |git-lfs/)([0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4})\b`)

func localTool(ctx context.Context, tool string, args ...string) string {
	cmd := exec.CommandContext(ctx, tool, args...)
	prepareTool(cmd)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=")
	cmd.WaitDelay = time.Second
	b, e := cmd.Output()
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func versionOnly(out string) string {
	if m := toolVersion.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return "未检测到，请检查安装与 PATH"
}

// 由 Git 自行解析 insteadOf。仅读取最终地址，不发出 fetch 或 push。
func (c *Client) mapping(ctx context.Context, dir string) string {
	if dir == "" {
		return "未选择工作目录"
	}
	if !filepath.IsAbs(dir) {
		return "目录无效"
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return "请选择 Git 仓库根目录"
	}
	remote := localTool(ctx, "git", "-C", dir, "remote", "get-url", "origin")
	if remote == "" {
		return "无法读取 origin，请检查 Git 和目录权限"
	}
	u, e := url.Parse(remote)
	if e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "origin 未映射到本机助手，请核对克隆命令"
	}
	if u.Host != c.addr {
		return "映射端口与当前助手不一致"
	}
	if _, _, _, ok := link.GitPath(u.Path + "/info/refs"); !ok {
		return "映射的仓库路径无效"
	}
	return "origin 已映射至当前助手"
}

// 独立包从飞牛清单注入客户端版本。直接运行源码时避免误报正式版本。
var gatewayRelease = "开发版"

var releaseVersion = regexp.MustCompile(`^[0-9]{1,4}(?:\.[0-9]{1,4}){2}(?:-[0-9]{1,4})?$`)

// 只采纳远端报告的版本号与有效限速值，禁止将未知响应头原文复制到报告。
func siteReport(h http.Header) string {
	version, rate := "未报告", "未报告"
	if v := h.Get("X-FnGit-Version"); releaseVersion.MatchString(v) && len(h.Values("X-FnGit-Version")) == 1 {
		version = v
	}
	if raw := h.Get("X-FnGit-Bulk-KiB"); len(h.Values("X-FnGit-Bulk-KiB")) == 1 {
		if n, err := strconv.Atoi(raw); err == nil && strconv.Itoa(n) == raw && link.ValidRate(n) {
			rate = "不限速"
			if n > 0 {
				rate = fmt.Sprintf("%d KiB/s", n)
			}
		}
	}
	return "飞牛版本    " + version + "    全站大文件上限    " + rate
}

func probeChannel(ctx context.Context, s *link.Socket) (string, string, bool) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://link/ready", nil)
	res, e := s.Transport.RoundTrip(req)
	if e != nil {
		return "未响应，请检查网络和登录", "", false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return "握手异常，请重新登录", "", false
	}
	switch res.Header.Get("X-FnGit-Transport") {
	case "ws":
		return "WebSocket", siteReport(res.Header), true
	case "http":
		return "HTTP 备用通道", siteReport(res.Header), true
	default:
		return "已连通，旧版飞牛端未报告通道类型", siteReport(res.Header), true
	}
}

func (c *Client) diagnose(parent context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	c.mu.RLock()
	s, m, reconnects, last, pending := c.peer, c.traffic, c.reconnects, c.lastFailure, c.ticket != ""
	c.mu.RUnlock()
	state := "未连接，请先登录飞牛"
	site := ""
	if pending {
		state = "等待配对，请检查登录或连接窗口"
	}
	active := 0
	var down, up float64
	start := time.Now()
	var beforeDown, beforeUp int64
	if m != nil {
		beforeDown, beforeUp = m.down.Load(), m.up.Load()
	}
	if s != nil && !s.IsClosed() {
		active = s.NumStreams()
		transport, settings, ok := probeChannel(ctx, s)
		if ok {
			site = "\n" + settings
			state = fmt.Sprintf("%s  ·  往返 %d ms", transport, time.Since(start).Milliseconds())
		} else {
			state = transport
			last = "飞牛通道探测失败"
			c.mu.Lock()
			if c.peer == s {
				c.lastFailure = last
			}
			c.mu.Unlock()
		}
	}
	var git, lfs, mapping string
	if !c.unified {
		git = versionOnly(localTool(ctx, "git", "--version"))
		lfs = versionOnly(localTool(ctx, "git-lfs", "version"))
		mapping = c.mapping(ctx, dir)
	}
	if m != nil {
		if pause := time.Second - time.Since(start); pause > 0 {
			select {
			case <-time.After(pause):
			case <-ctx.Done():
			}
		}
		elapsed := time.Since(start).Seconds() * 1024
		down = float64(m.down.Load()-beforeDown) / elapsed
		up = float64(m.up.Load()-beforeUp) / elapsed
	}
	c.mu.RLock()
	if c.peer != s {
		state = "诊断期间连接变化，请重新检查"
		site = ""
	}
	c.mu.RUnlock()
	if last == "" {
		last = "本次连接未记录异常"
	}
	rate := "不限速"
	if c.pace.Rate() > 0 {
		rate = fmt.Sprintf("%d KiB/s", c.pace.Rate())
	}
	if c.unified {
		site = strings.Replace(site, "全站大文件上限", "全站共享上限", 1)
		return fmt.Sprintf("Fn统一网关 %s  ·  连接诊断\n本机回环端口    正常\n飞牛通道    %s%s\n活动请求    %d    自动重连成功    %d 次\n接收    %.1f KiB/s    发送    %.1f KiB/s\n本机 HTTP 下载上限    %s\n最近异常    %s", gatewayRelease, state, site, active, reconnects, down, up, rate, last)
	}
	return fmt.Sprintf("Fn统一网关 0.4.4-3  ·  连接诊断\n本机回环端口    正常\n飞牛通道    %s%s\n活动请求    %d    自动重连成功    %d 次\n接收    %.1f KiB/s    发送    %.1f KiB/s\n本机 Git    %s\nGit LFS    %s\n仓库映射    %s\n本机大文件上限    %s\n最近异常    %s", state, site, active, reconnects, down, up, git, lfs, mapping, rate, last)
}
