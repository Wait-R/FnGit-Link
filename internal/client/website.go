package client

import (
	"net/http"
	"net/url"
	"strings"

	"fngitlink/internal/link"
)

func NewUnified(addr string) *Client {
	c := New(addr)
	c.unified = true
	c.EnableDesktop()
	return c
}

func (c *Client) base() string {
	if c.unified {
		return link.GatewayBase
	}
	return link.Base
}

func (c *Client) siteHost(id string) string {
	return strings.ToLower(id) + ".localhost:" + strings.TrimPrefix(c.addr, "127.0.0.1:")
}

// 每个服务占用一个独立的浏览器源。控制台和固定 API 地址依然只走回环 IP。
func (c *Client) website(w http.ResponseWriter, r *http.Request) {
	id, _, _ := strings.Cut(r.Host, ".")
	id = strings.ToUpper(id)
	if !validKey.MatchString(id) || !link.LocalOnly(r, c.siteHost(id)) {
		http.Error(w, "本机地址无效", 403)
		return
	}
	h := r.Header
	origin := h.Get("Origin")
	if strings.HasPrefix(origin, extensionScheme) {
		c.extensionRequest(w, r, id)
		return
	}
	if len(h.Values("Origin")) > 1 || (origin != "" && origin != "http://"+r.Host) ||
		h.Get("Sec-Fetch-Dest") == "serviceworker" || h.Get("Service-Worker") != "" {
		http.Error(w, "请从此服务自己的地址访问", 403)
		return
	}
	if site := h.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" &&
		!(r.Method == "GET" && h.Get("Sec-Fetch-Mode") == "navigate" && h.Get("Sec-Fetch-Dest") == "document") {
		http.Error(w, "不允许跨站访问", 403)
		return
	}
	c.mu.RLock()
	s := c.peer
	c.mu.RUnlock()
	if s == nil || s.IsClosed() {
		http.Error(w, "请打开 Fn统一网关并登录飞牛。", 503)
		return
	}
	prefix := "/web/" + id
	req := r.Clone(r.Context())
	req.URL.Path = prefix + r.URL.Path
	req.URL.RawPath = prefix + r.URL.EscapedPath()
	leave := c.enterActive()
	if leave == nil {
		http.Error(w, "网关正在更新", http.StatusServiceUnavailable)
		return
	}
	defer leave()
	link.RelayWebsite(c.pace.Forward(w, req), req, s.Transport, id)
}

func (c *Client) openWebsite(w http.ResponseWriter, r *http.Request, id string) bool {
	if !c.unified || r.Method != "GET" || !validKey.MatchString(id) || r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document" {
		return false
	}
	prefix := "/f/" + id
	_, path := link.ForwardPath(r.URL.Path)
	dest := url.URL{Scheme: "http", Host: c.siteHost(id), Path: path, RawPath: strings.TrimPrefix(r.URL.EscapedPath(), prefix), RawQuery: r.URL.RawQuery}
	w.Header().Set("Location", dest.String())
	w.WriteHeader(http.StatusFound)
	return true
}
