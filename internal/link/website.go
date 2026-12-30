package link

import (
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// 网页使用独立的 *.localhost 源。跨通道只携带服务标识和请求路径，
// 不在飞牛管理页面上运行服务脚本，也不接受请求方指定的目标主机。
func RelayWebsite(w http.ResponseWriter, r *http.Request, tr http.RoundTripper, id string) {
	siteProxy(w, r, tr, "link", id, false)
}

func ProxyWebsite(w http.ResponseWriter, r *http.Request, host string) {
	id, _ := ForwardPath(r.URL.Path)
	siteProxy(w, r, LocalTransport, host, id, true)
}

func siteProxy(w http.ResponseWriter, r *http.Request, tr http.RoundTripper, host, id string, provider bool) {
	prefix := "/web/" + id
	if r.Method == http.MethodConnect || r.URL.IsAbs() || !strings.HasPrefix(r.URL.EscapedPath(), prefix+"/") ||
		(r.Header.Get("Upgrade") != "" && !strings.EqualFold(r.Header.Get("Upgrade"), "websocket")) {
		http.Error(w, "仅支持网页 HTTP 请求", 400)
		return
	}
	if r.ProtoMajor == 1 && r.ContentLength != 0 {
		_ = http.NewResponseController(w).EnableFullDuplex()
	}
	u := *r.URL
	u.Scheme, u.Host, u.User = "http", host, nil
	if provider {
		raw := strings.TrimPrefix(u.EscapedPath(), prefix)
		u.Path = strings.TrimPrefix(u.Path, prefix)
		u.RawPath = raw
	}
	(&httputil.ReverseProxy{Transport: tr, FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = &u
			p.Out.Host = host
			for k := range p.Out.Header {
				key := strings.ToLower(k)
				if strings.HasPrefix(key, "x-trim-") || strings.HasPrefix(key, "x-fngit-") || strings.HasPrefix(key, "x-forwarded-") || key == "x-real-ip" || key == "referer" {
					p.Out.Header.Del(k)
				}
			}
			if !provider {
				p.Out.Header.Set(ShareHeader, id)
			} else if p.Out.Header.Get("Origin") != "" {
				p.Out.Header.Set("Origin", "http://"+host)
			}
			if provider && strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
				p.Out.Header.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode == http.StatusSwitchingProtocols {
				if m := trafficFor(r.Context()); m != nil {
					if stream, ok := res.Body.(io.ReadWriteCloser); ok {
						res.Body = &countUpgrade{stream, r.Context(), m}
					}
				}
				return nil
			}
			if provider {
				if r.Method != "HEAD" {
					prepareStream(r.Context(), res, 15*time.Second)
				}
				if res.StatusCode >= 300 && res.StatusCode < 400 {
					loc := res.Header.Get("Location")
					if dest, err := url.Parse(loc); err == nil && dest.Host != "" && dest.User == nil && (dest.Scheme == "" || dest.Scheme == "http") &&
						(dest.Host == u.Host || strings.EqualFold(dest.Host, "localhost:"+u.Port())) {
						// 即便原路径以双斜线开头，也始终留在当前站点。
						dest.Host, dest.Scheme = "", ""
						path := strings.TrimLeft(dest.EscapedPath(), "/")
						dest.RawPath = "/" + path
						dest.Path, _ = url.PathUnescape(dest.RawPath)
						res.Header.Set("Location", dest.String())
					}
				}
			}
			for _, key := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Clear-Site-Data", "Service-Worker-Allowed", "Alt-Svc", "Report-To", "NEL"} {
				res.Header.Del(key)
			}
			// 仅允许当前网页域内的会话，禁止下游声明父域 Cookie。
			cookies := res.Cookies()
			res.Header.Del("Set-Cookie")
			for _, c := range cookies {
				c.Domain = ""
				if value := c.String(); value != "" {
					res.Header.Add("Set-Cookie", value)
				}
			}
			res.Header.Set("Referrer-Policy", "no-referrer")
			res.Header.Set("Cross-Origin-Resource-Policy", "same-origin")
			res.Header.Add("Content-Security-Policy", "frame-ancestors 'none'")
			res.Header.Set("Cache-Control", "no-store")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "无法连接本机服务，请检查已发布的端口。", 502)
		},
	}).ServeHTTP(w, r)
}
