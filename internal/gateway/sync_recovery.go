package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// 使用固定文案记录原因。不得把令牌、签名下载链接或 GitHub 返回的原始文本写入历史。
type hubFailure struct {
	message        string
	pause, limited bool
	until          int64
}

func (e *hubFailure) Error() string  { return e.message }
func temporary(message string) error { return &hubFailure{message: message} }
func hubInterrupted(err error) bool {
	var failure *hubFailure
	return errors.As(err, &failure)
}

func retryAfter(h http.Header, now time.Time) int64 {
	var until int64
	if v := h.Get("Retry-After"); v != "" {
		if seconds, e := strconv.ParseUint(v, 10, 31); e == nil {
			until = now.Unix() + int64(seconds)
		} else if at, e := http.ParseTime(v); e == nil {
			until = at.Unix()
		}
	}
	if h.Get("X-RateLimit-Remaining") == "0" {
		if n, e := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); e == nil && n <= 253402300799 {
			until = max(until, n)
		}
	}
	return until
}

func hubHTTPError(resp *http.Response, authorized bool) error {
	code, h := resp.StatusCode, resp.Header
	wait := retryAfter(h, time.Now())
	switch {
	case code == 429 || code == 403 && (h.Get("Retry-After") != "" || h.Get("X-RateLimit-Remaining") == "0"):
		return &hubFailure{message: fmt.Sprintf("GitHub 限流（HTTP %d），等待额度恢复", code), limited: true, until: wait}
	case authorized && code == 401:
		return &hubFailure{message: "GitHub 拒绝凭据（HTTP 401），请在 HTTPS 设置页更换令牌", pause: true}
	case authorized && code == 403:
		return &hubFailure{message: "GitHub 拒绝访问（HTTP 403），请核对令牌权限、组织授权和访问限制", pause: true}
	case code == 408 || code >= 500 || !authorized && (code == 401 || code == 403):
		return &hubFailure{message: fmt.Sprintf("GitHub 传输暂时不可用（HTTP %d）", code), until: wait}
	case code == 404:
		return errors.New("GitHub 未找到资源（HTTP 404），请核对仓库名称和可见范围")
	default:
		return fmt.Errorf("GitHub 返回 HTTP %d，请检查仓库状态与请求参数", code)
	}
}

func (c syncConfig) due(now int64) bool {
	if !c.Enabled || now < c.RetryAt {
		return false
	}
	// 进程重启后，旧的 running 记录没有对应协程。存活的任务由 syncRuns 防止重复启动。
	return c.Status == "queued" || c.Status == "running" || c.RetryAt != 0 || now-c.Started >= 300
}

func (c *syncConfig) finishSync(err error, now int64) {
	c.Last = now
	c.RetryAt, c.Limited = 0, false
	if err == nil {
		c.Attempts = 0
		c.Status, c.Detail = "ok", "分支、标签和协作记录已检查"
		return
	}
	c.Status, c.Detail = "attention", err.Error()
	var failure *hubFailure
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		failure = &hubFailure{message: "同步超时"}
	case errors.Is(err, context.Canceled):
		c.Status = "canceled"
		c.Detail = "同步已取消，下次同步时重新核对两端"
		c.Attempts = 0
		return
	case !errors.As(err, &failure):
		c.Attempts = 0
		return
	}
	if failure.pause {
		c.Enabled, c.Paused = false, true
		c.Attempts = 0
		c.Detail = failure.message + "。已暂停，保留同步记录"
		return
	}
	c.Attempts = min(max(c.Attempts, 0), 999999) + 1
	delay := min(int64(60)<<min(c.Attempts-1, 5), 1800)
	c.RetryAt = max(now+delay, failure.until)
	c.Limited = failure.limited
	c.Detail = fmt.Sprintf("%s。连续失败 %d 次，将自动重新核对两端", failure.message, c.Attempts)
}
