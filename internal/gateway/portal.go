package gateway

import (
	"embed"
	"net/http"
	"strings"
)

//go:embed portal.html portal.css portal.js
var ui embed.FS

// 浏览器仅管理自己的服务。所有业务流量经已配对通道传输，
// 不能在 fnOS 的管理域名下直接执行下游网页脚本。
func (g *Gateway) portal(w http.ResponseWriter, r *http.Request, uid, path string) {
	switch {
	case path == "/v1/share":
		g.shareAPI(w, r, uid, false)
	case path == "/v1/bandwidth":
		if !g.manages(uid, isAdmin(r)) {
			problem(w, 403, "仅安装账号可设置")
			return
		}
		g.bandwidth(w, r)
	case path == "/v1/ports":
		g.portsAPI(w, r, uid)
	case path == "/v1/helpers" || strings.HasPrefix(path, "/v1/helpers/"):
		g.serveHelpers(w, r, path)
	case path == "/v1/desktop" || strings.HasPrefix(path, "/v1/desktop/"):
		g.desktopHTTP(w, r, uid, path)
	case path == "/v1/session" && r.Method == "GET":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("FnGateway ready"))
	case r.Method == "GET" || r.Method == "HEAD":
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self' ws://127.0.0.1:*; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		name, mime := "", ""
		switch path {
		case "", "/":
			name, mime = "portal.html", "text/html"
		case "/portal.css":
			name, mime = "portal.css", "text/css"
		case "/portal.js":
			name, mime = "portal.js", "text/javascript"
		case "/pairing.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Write([]byte(pairing))
			return
		default:
			http.NotFound(w, r)
			return
		}
		data, _ := ui.ReadFile(name)
		w.Header().Set("Content-Type", mime+"; charset=utf-8")
		w.Write(data)
	default:
		http.NotFound(w, r)
	}
}
