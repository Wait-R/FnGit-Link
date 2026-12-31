package client

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"fngitlink/internal/link"
)

const extensionScheme = "chrome-extension://"

var extensionID = regexp.MustCompile("^[a-p]{32}$")

// 配置只属于访问端当前端口、设备与账号。每个服务至多授权一个扩展。
type extensionGrant struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
}

func (c *Client) extensionFile() string {
	return filepath.Join(c.fwd.storage, "extensions-"+c.fwd.profile+"-"+c.fwd.uid+".json")
}

// 增删由 actions 串行化。请求只在读取授权及对应通道时短暂持有 mu。
func (c *Client) applyExtensions(ids map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, grant := range c.fwd.extensions {
		if ids[key] != grant.id {
			grant.cancel()
			delete(c.fwd.extensions, key)
		}
	}
	if c.fwd.extensions == nil {
		c.fwd.extensions = make(map[string]extensionGrant)
	}
	for key, id := range ids {
		if c.fwd.extensions[key].id == id {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		c.fwd.extensions[key] = extensionGrant{id, ctx, cancel}
	}
}
func (c *Client) loadExtensions() {
	if !c.unified || c.fwd.storage == "" {
		return
	}
	raw, err := os.ReadFile(c.extensionFile())
	if os.IsNotExist(err) {
		return
	}
	var ids map[string]string
	if err != nil || len(raw) > 16384 || json.Unmarshal(raw, &ids) != nil || ids == nil || len(ids) > link.MaxForwards {
		c.fwd.extensionError = true
		return
	}
	for key, id := range ids {
		if !validKey.MatchString(key) || !extensionID.MatchString(id) {
			c.fwd.extensionError = true
			return
		}
	}
	c.applyExtensions(ids)
}

func (c *Client) setExtension(key, id string, gen uint64, clear bool) error {
	st := c.status()
	c.forwardStatus(&st)
	if !c.unified || !c.desktop || !st.Ready || c.fwd.storage == "" || st.Generation != gen {
		return errors.New("当前连接已变化，请刷新后重新设置")
	}
	next := make(map[string]string)
	if !clear {
		if c.fwd.extensionError {
			return errors.New("扩展授权配置无法读取，请先清除本机扩展授权")
		}
		if !validKey.MatchString(key) {
			return errors.New("请选择 HTTP 服务")
		}
		for k, g := range c.fwd.extensions {
			next[k] = g.id
		}
		if id == "" {
			if next[key] == "" {
				return errors.New("当前服务尚未授权扩展")
			}
			delete(next, key)
		} else {
			if !extensionID.MatchString(id) {
				return errors.New("请输入由 a 至 p 组成的 32 位扩展 ID")
			}
			found := false
			for _, row := range st.Forwards {
				if row.ID == key && row.Online && !row.TCP {
					found = true
					break
				}
			}
			if !found {
				return errors.New("请选择当前账号在线的 HTTP 服务")
			}
			next[key] = id
			if len(next) > link.MaxForwards {
				return errors.New("扩展授权已达上限，请先撤销不用的授权")
			}
		}
	}
	if saveLocal(c.extensionFile(), next) != nil {
		return errors.New("本机扩展授权保存失败，原配置未变")
	}
	c.applyExtensions(next)
	c.fwd.extensionError = false
	return nil
}

// 扩展只可访问指定的两个接口。严格匹配原始路径，不允许编码路径、额外查询或方法覆盖。
func extensionMethod(r *http.Request) string {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path {
		return ""
	}
	switch r.URL.Path {
	case "/v1/models":
		return http.MethodGet
	case "/v1/chat/completions":
		return http.MethodPost
	}
	return ""
}
func permittedHeaders(h http.Header) bool {
	for _, line := range h.Values("Access-Control-Request-Headers") {
		for _, value := range strings.Split(line, ",") {
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "accept", "authorization", "content-type", "accept-language", "cache-control", "pragma":
			default:
				return false
			}
		}
	}
	return true
}

func validExtensionRequest(r *http.Request, method string) bool {
	h := r.Header
	if method == "" || len(h.Values("Origin")) != 1 || len(r.Trailer) != 0 {
		return false
	}
	for _, k := range []string{"Upgrade", "Service-Worker", "Sec-Fetch-User", "X-HTTP-Method-Override", "X-Method-Override", "X-HTTP-Method"} {
		if h.Values(k) != nil {
			return false
		}
	}
	for key, value := range map[string]string{"Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"} {
		if vs := h.Values(key); len(vs) > 0 && (len(vs) != 1 || vs[0] != value) {
			return false
		}
	}
	if r.Method == http.MethodOptions {
		if r.ContentLength != 0 || len(h.Values("Access-Control-Request-Method")) != 1 || h.Get("Access-Control-Request-Method") != method || !permittedHeaders(h) {
			return false
		}
		p := h.Values("Access-Control-Request-Private-Network")
		return len(p) == 0 || len(p) == 1 && p[0] == "true"
	}
	if r.Method != method || len(h.Values("Authorization")) > 1 {
		return false
	}
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "access-control-request-") {
			return false
		}
	}
	if r.Method == http.MethodGet {
		return r.ContentLength == 0
	}
	t, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return len(h.Values("Content-Type")) == 1 && err == nil && t == "application/json"
}

// 不转交浏览器 Cookie、来源或上游的跨域策略。响应体交给既有流式代理直接发送。
type extensionTransport struct{ http.RoundTripper }

func (tr extensionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := tr.RoundTripper.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == 101 || res.StatusCode >= 300 && res.StatusCode < 400 {
		res.Body.Close()
		return nil, errors.New("扩展接口不允许重定向或协议升级")
	}
	header := make(http.Header)
	for _, key := range []string{"Content-Type", "Content-Length", "Content-Encoding", "Retry-After"} {
		if v := res.Header.Values(key); len(v) > 0 {
			header[key] = v
		}
	}
	header.Set("Cache-Control", "no-store")
	res.Header = header
	res.Trailer = nil
	return res, nil
}
func (c *Client) extensionRequest(w http.ResponseWriter, r *http.Request, key string) {
	c.mu.RLock()
	s := c.peer
	grant, ok := c.fwd.extensions[key]
	c.mu.RUnlock()
	method := extensionMethod(r)
	if !ok || r.Header.Get("Origin") != extensionScheme+grant.id || !validExtensionRequest(r, method) {
		http.Error(w, "此扩展未获当前服务或接口的访问权限", http.StatusForbidden)
		return
	}
	if s == nil || s.IsClosed() || grant.ctx.Err() != nil {
		http.Error(w, "请重新连接飞牛", 503)
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", extensionScheme+grant.id)
	h.Add("Vary", "Origin")
	h.Set("Cache-Control", "no-store")
	if r.Method == http.MethodOptions {
		h.Add("Vary", "Access-Control-Request-Method, Access-Control-Request-Headers, Access-Control-Request-Private-Network")
		h.Set("Access-Control-Allow-Methods", method)
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Accept-Language, Cache-Control, Pragma")
		h.Set("Access-Control-Max-Age", "0")
		if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
			h.Set("Access-Control-Allow-Private-Network", "true")
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	leave := c.enterActive()
	if leave == nil {
		http.Error(w, "网关正在更新", 503)
		return
	}
	defer leave()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(grant.ctx, cancel)
	defer stop()
	req := r.Clone(ctx)
	req.Header = make(http.Header)
	for _, k := range []string{"Accept", "Accept-Language", "Authorization", "Content-Type"} {
		if v := r.Header.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.URL.Path = "/f/" + key + r.URL.Path
	req.URL.RawPath = ""
	link.Proxy(c.pace.Forward(w, req), req, extensionTransport{s.Transport}, "link", req.URL.Path, "")
}
