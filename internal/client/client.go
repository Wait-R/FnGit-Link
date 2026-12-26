// Package client hosts the local-only FnGit Link console and a single HTTP mapping.
package client

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fngitlink/internal/link"
	"github.com/coder/websocket"
)

//go:embed console.html
var console []byte
var validKey = regexp.MustCompile("^[A-Z2-7]{26}$")
var hostPattern = regexp.MustCompile("^[A-Za-z0-9.:-]+$")

type Status struct {
	Online   bool
	Origin   string
	Mode     string
	Port     int
	Key      string
	Requests int64
}
type Client struct {
	addr     string
	actions  sync.Mutex
	mu       sync.RWMutex
	peer     *link.Socket
	ticket   string
	origin   string
	mode     string
	port     int
	key      string
	listener *http.Server
	live     context.Context
	stopLive context.CancelFunc
	count    atomic.Int64
}

func New(addr string) *Client { return &Client{addr: addr} }
func (c *Client) status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	st := Status{Online: c.peer != nil && !c.peer.IsClosed(), Origin: c.origin, Mode: c.mode, Port: c.port, Requests: c.count.Load()}
	if c.mode == "publish" {
		st.Key = c.key
	}
	return st
}
func originOf(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (strings.TrimRight(u.Path, "/") != link.Base && strings.TrimRight(u.Path, "/") != "") {
		return "", errors.New("请复制登录后的 FnGit Link 应用地址，不要使用 FN ID 短网址")
	}
	if !hostPattern.MatchString(u.Hostname()) || u.Host == "fnos.net" || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("请使用飞牛设备的完整应用域名")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !(ip.IsLoopback() || ip.IsPrivate()) {
			return "", errors.New("外网连接必须使用 HTTPS")
		}
	}
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}
func (c *Client) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !link.LocalOnly(r, c.addr) {
		http.Error(w, "loopback only", 403)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	path := r.URL.Path
	switch {
	case path == "/" && r.Method == "GET":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Write(console)
	case path == "/pair" && r.Method == "GET":
		c.accept(w, r)
	case strings.HasPrefix(path, link.Repo+"/") && link.NoBrowser(r):
		c.mu.RLock()
		s := c.peer
		c.mu.RUnlock()
		if s == nil || s.IsClosed() {
			http.Error(w, "FnGit Link offline. Reconnect in your browser.", 503)
			return
		}
		link.Proxy(w, r, s.Transport, "link", path, "")
	case path == "/api":
		if r.Method != "POST" || r.Header.Get("Origin") != "http://"+c.addr || r.Header.Get("X-FnGit-UI") != "1" {
			http.Error(w, "local console only", 403)
			return
		}
		var in struct {
			Action, URL, Key string
			Port             int
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
			http.Error(w, "配置无效", 400)
			return
		}
		c.actions.Lock()
		defer c.actions.Unlock()
		var redirect string
		var err error
		switch in.Action {
		case "status":
		case "connect":
			var origin string
			if origin, err = originOf(in.URL); err == nil {
				c.disconnect()
				c.mu.Lock()
				c.origin = origin
				c.ticket = rand.Text()
				_, port, _ := net.SplitHostPort(c.addr)
				redirect = origin + link.Base + "/#pair=" + port + "." + c.ticket
				c.mu.Unlock()
			}
		case "disconnect":
			c.disconnect()
		case "stop":
			c.stop()
		case "publish", "use":
			err = c.start(r.Context(), in.Action, in.Port, strings.ToUpper(strings.TrimSpace(in.Key)))
		default:
			err = errors.New("未知操作")
		}
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Status
			Redirect string
		}{c.status(), redirect})
	default:
		http.NotFound(w, r)
	}
}
func (c *Client) accept(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	origin := c.origin
	ticket := c.ticket
	c.mu.RUnlock()
	if origin == "" || ticket == "" || r.Header.Get("Origin") != origin {
		http.Error(w, "Open the local console to pair.", 403)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{origin}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(128)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	kind, p, err := ws.Read(ctx)
	cancel()
	if err != nil || kind != websocket.MessageText || subtle.ConstantTimeCompare([]byte(ticket), p) != 1 {
		return
	}
	s, err := link.Connect(ws, true)
	if err != nil {
		return
	}
	defer s.Close()
	if err := s.Call(context.Background(), "/ready", ""); err != nil {
		return
	}
	c.mu.Lock()
	if ticket != c.ticket || c.peer != nil {
		c.mu.Unlock()
		return
	}
	c.peer = s
	c.mu.Unlock()
	defer func() {
		c.actions.Lock()
		defer c.actions.Unlock()
		c.mu.Lock()
		if c.peer == s {
			c.peer = nil
			c.clearLocked()
		}
		c.mu.Unlock()
	}()
	s.Serve(http.HandlerFunc(c.provide))
}

func (c *Client) clearLocked() {
	if c.stopLive != nil {
		c.stopLive()
		c.stopLive = nil
	}
	if c.listener != nil {
		c.listener.Close()
		c.listener = nil
	}
	c.mode = ""
	c.key = ""
	c.port = 0
}
func (c *Client) disconnect() {
	c.mu.Lock()
	s := c.peer
	c.peer = nil
	c.ticket = ""
	c.origin = ""
	c.clearLocked()
	c.mu.Unlock()
	if s != nil {
		go s.Close()
	}
}
func (c *Client) Close() { c.actions.Lock(); defer c.actions.Unlock(); c.disconnect() }
func (c *Client) stop() {
	c.mu.Lock()
	s, key, mode := c.peer, c.key, c.mode
	c.clearLocked()
	c.mu.Unlock()
	if mode == "publish" && s != nil {
		_ = s.Call(context.Background(), "/unpublish", key)
	}
}

// Native Node.js fetch (including Node-based model clients) sends
// Sec-Fetch-Mode: cors without any browser origin or navigation metadata.
// Keep browser requests off the shared port, including cross-site subresources.
func localAPIRequest(r *http.Request) bool {
	for _, name := range []string{"Origin", "Referer", "Sec-Fetch-Site", "Sec-Fetch-Dest", "Sec-Fetch-User", "Access-Control-Request-Method"} {
		if r.Header.Values(name) != nil {
			return false
		}
	}
	modes := r.Header.Values("Sec-Fetch-Mode")
	return len(modes) == 0 || (len(modes) == 1 && modes[0] == "cors")
}

func (c *Client) start(ctx context.Context, mode string, port int, key string) error {
	if port < 1 || port > 65535 || c.addr == "127.0.0.1:"+strconv.Itoa(port) {
		return errors.New("端口范围为 1 到 65535，且不能使用助手管理端口")
	}
	c.mu.RLock()
	s, active := c.peer, c.mode
	c.mu.RUnlock()
	if s == nil || s.IsClosed() {
		return errors.New("请先连接飞牛")
	}
	if active != "" {
		return errors.New("请先停止当前端口映射")
	}
	addr := "127.0.0.1:" + strconv.Itoa(port)
	var ln net.Listener
	var srv *http.Server
	switch mode {
	case "publish":
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			return fmt.Errorf("本机 %d 端口没有响应，请先启动 HTTP 服务", port)
		}
		conn.Close()
		key = rand.Text()
		if err = s.Call(ctx, "/publish", key); err != nil {
			return err
		}
	case "use":
		if !validKey.MatchString(key) {
			return errors.New("请粘贴服务端生成的完整配对密钥")
		}
		if err := s.Call(ctx, "/check", key); err != nil {
			return err
		}
		var err error
		ln, err = net.Listen("tcp4", addr)
		if err != nil {
			return fmt.Errorf("本机 %d 端口被占用或无法绑定，请换一个端口", port)
		}
		srv = &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 65536, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !link.LocalOnly(r, addr) || !localAPIRequest(r) {
				http.Error(w, "local API clients only", 403)
				return
			}
			c.count.Add(1)
			link.Proxy(w, r, s.Transport, "link", "/use"+r.URL.Path, key)
		})}
	default:
		return errors.New("请选择正确的服务角色")
	}
	c.mu.Lock()
	if c.peer != s || s.IsClosed() {
		c.mu.Unlock()
		if ln != nil {
			ln.Close()
		}
		return errors.New("连接发生变化，请重试")
	}
	c.count.Store(0)
	c.mode = mode
	c.port = port
	c.key = key
	c.listener = srv
	c.live, c.stopLive = context.WithCancel(context.Background())
	c.mu.Unlock()
	if srv != nil {
		go srv.Serve(ln)
	}
	return nil
}
func (c *Client) provide(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	mode, key, port, live := c.mode, c.key, c.port, c.live
	c.mu.RUnlock()
	if mode != "publish" || key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(r.Header.Get(link.ShareHeader))) != 1 {
		http.Error(w, "service not shared", 403)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	detach := context.AfterFunc(live, cancel)
	defer detach()
	c.count.Add(1)
	link.Proxy(w, r.WithContext(ctx), link.LocalTransport, "127.0.0.1:"+strconv.Itoa(port), r.URL.Path, "")
}
