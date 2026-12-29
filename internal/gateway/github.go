package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type gitHubRemote struct {
	slug, token, gitURL, api, uploads string
	client                            *http.Client
	local                             bool // injected loopback fixture, never populated from HTTP configuration
}

// 仅限制请求发完后等首个响应头的时间，大对象上传和下载沿用原有的整次请求上限。
var hubTransport = func() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 90 * time.Second
	return tr
}()

func newGitHub(slug, token string) *gitHubRemote {
	return &gitHubRemote{slug: slug, token: token, gitURL: "https://github.com/" + slug + ".git", api: "https://api.github.com/repos/" + slug, uploads: "https://uploads.github.com/repos/" + slug, client: &http.Client{Transport: hubTransport, Timeout: 12 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func fingerprint(v ...string) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (r *gitHubRemote) send(ctx context.Context, method, target, content, accept string, body io.Reader, size int64, auth bool) (*http.Response, error) {
	req, e := http.NewRequestWithContext(ctx, method, target, body)
	if e != nil {
		return nil, errors.New("GitHub 地址无效")
	}
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "FnGit-Link")
	if auth {
		if content == lfsMime {
			req.SetBasicAuth("x-access-token", r.token)
		} else {
			req.Header.Set("Authorization", "Bearer "+r.token)
		}
	}
	if size >= 0 {
		req.ContentLength = size
	}
	resp, e := r.client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, temporary("GitHub 连接失败或请求超时")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		if resp.StatusCode == 302 && auth && method == "GET" && accept == "application/octet-stream" {
			u, e := resp.Location()
			if e == nil && safeStorage(u) {
				return r.send(ctx, "GET", u.String(), "", accept, nil, 0, false)
			}
		}
		return nil, hubHTTPError(resp, auth)
	}
	return resp, nil
}
func safeStorage(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return strings.HasSuffix(h, ".githubusercontent.com") || strings.HasSuffix(h, ".amazonaws.com") && strings.HasPrefix(h, "github-")
}
func decodeHub(body io.ReadCloser, out any) error {
	defer body.Close()
	b, e := io.ReadAll(io.LimitReader(body, 16<<20+1))
	if e != nil {
		return temporary("GitHub 响应读取中断")
	}
	if len(b) > 16<<20 || json.Unmarshal(b, out) != nil {
		return errors.New("GitHub 响应过大或格式异常")
	}
	return nil
}
func (r *gitHubRemote) request(ctx context.Context, method, path string, data, out any) error {
	var in io.Reader
	if data != nil {
		b, e := json.Marshal(data)
		if e != nil {
			return errors.New("无法编码同步数据")
		}
		in = bytes.NewReader(b)
	}
	res, e := r.send(ctx, method, r.api+"/"+path, "application/json", "application/vnd.github+json", in, -1, true)
	if e != nil {
		return e
	}
	if out == nil {
		res.Body.Close()
		return nil
	}
	return decodeHub(res.Body, out)
}
func pages[T any](ctx context.Context, r *gitHubRemote, path string) ([]T, error) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	var all []T
	for page := 1; page <= 51; page++ {
		var next []T
		if e := r.request(ctx, "GET", fmt.Sprintf("%s%sper_page=100&page=%d", path, sep, page), nil, &next); e != nil {
			return nil, e
		}
		if len(next)+len(all) > 5000 {
			break
		}
		all = append(all, next...)
		if len(next) < 100 {
			return all, nil
		}
	}
	return nil, errors.New("GitHub 单类记录超过 5000 条，请分批处理")
}
