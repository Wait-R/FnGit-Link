// Package client hosts the local-only FnGit Link console and account-scoped HTTP services.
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
	AccountID  string
	Rules      bool `json:",omitempty"`
	Suggested  int  `json:",omitempty"`
	Rate       int
	DeviceName string
	Username   string
	Outgoing   []link.Permission
	Inactive   []link.Listing `json:",omitempty"`
	Devices    []link.Device
	Generation uint64
	Offer      string
	Forwards   []Forward
	Warning    string
	Ready      bool
	Online     bool
	Origin     string
	Mode       string
	Port       int
	Key        string
	Requests   int64
	Update     *UpdateStatus `json:",omitempty"`

	Profile         string `json:",omitempty"`
	IdentityChanged bool   `json:",omitempty"`
	ExtensionCount  int    `json:",omitempty"`
	ExtensionError  bool   `json:",omitempty"`
}
type Client struct {
	unified      bool
	pace         link.Pacer
	offer        string
	waitUntil    time.Time
	fwd          forwarding
	addr         string
	actions      sync.Mutex
	downloadMu   sync.RWMutex
	partsMu      sync.Mutex
	activeParts  map[string]bool
	desktop      bool
	queue        *downloadQueue
	workers      sync.WaitGroup
	mu           sync.RWMutex
	peer         *link.Socket
	traffic      *meter
	paired       bool
	reconnects   int
	generation   uint64
	lastFailure  string
	ticket       string
	origin       string
	mode         string
	port         int
	key          string
	listener     *http.Server
	live         context.Context
	stopLive     context.CancelFunc
	count        atomic.Int64
	activityMu   sync.Mutex
	handoffUntil time.Time
	active       atomic.Int64
	update       atomic.Pointer[updateManager]

	// Serialized by actions, including when an existing page reconnects.
	pinnedProfile, pinnedUID string
	identityChanged          bool
}

func New(addr string) *Client { return &Client{addr: addr} }
func (c *Client) status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	st := Status{Rate: c.pace.Rate(), Generation: c.generation, Offer: c.offer, Online: c.peer != nil && !c.peer.IsClosed(), Origin: c.origin, Mode: c.mode, Port: c.port, Requests: c.count.Load()}
	if c.mode == "publish" {
		st.Key = c.key
	}
	st.Update = c.updateSnapshot()
	return st
}

// enterActive 在代理/连接期间递增全局活动连接计数，返回的函数用于 defer 递减。
func (c *Client) enterActive() func() {
	c.activityMu.Lock()
	defer c.activityMu.Unlock()
	if time.Now().Before(c.handoffUntil) {
		return nil
	}
	c.active.Add(1)
	return func() { c.active.Add(-1) }
}
func originOf(raw string) (string, error) { return originAt(raw, link.Base) }
func originAt(raw, base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (strings.TrimRight(u.Path, "/") != base && strings.TrimRight(u.Path, "/") != "") {
		return "", errors.New("请使用已登录的飞牛应用地址，或在桌面应用内输入 FN Connect 入口")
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
	if c.unified && r.Host != c.addr {
		c.website(w, r)
		return
	}
	if !link.LocalOnly(r, c.addr) {
		http.Error(w, "loopback only", 403)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	path := r.URL.Path
	if c.unified && path != "/pair" && path != "/api" && !strings.HasPrefix(path, "/f/") {
		http.NotFound(w, r)
		return
	}
	switch {
	case path == "/" && r.Method == "GET":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Write(console)
	case path == "/device" && r.Method == "GET":
		// Linux's system browser only supplies its own HTTPS origin. This endpoint
		// is disarmed by default. A native confirmation is required before pairing.
		origin, err := originOf(r.Header.Get("Origin"))
		if err != nil || !strings.HasPrefix(origin, "https://") || origin != r.Header.Get("Origin") {
			http.Error(w, "HTTPS origin required", 403)
			return
		}
		c.mu.Lock()
		if time.Now().After(c.waitUntil) || c.offer != "" || c.peer != nil {
			c.mu.Unlock()
			http.Error(w, "not waiting", 403)
			return
		}
		until := c.waitUntil
		c.mu.Unlock()
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{origin}})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		c.mu.Lock()
		if c.waitUntil == until && c.offer == "" && c.peer == nil && time.Now().Before(until) {
			c.offer = origin
		}
		c.mu.Unlock()
	case path == "/pair" && r.Method == "GET":
		c.accept(w, r)
	case strings.HasPrefix(path, "/f/"):
		c.consumeForward(w, r)
	case strings.HasPrefix(path, "/git/") && link.NoBrowser(r):
		if r.Method == "POST" && r.ProtoMajor == 1 {
			_ = http.NewResponseController(w).EnableFullDuplex()
		}
		_, _, route, ok := link.GitPath(path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		c.mu.RLock()
		s := c.peer
		c.mu.RUnlock()
		if s == nil || s.IsClosed() {
			http.Error(w, "FnGit Link offline. Reconnect in your browser.", 503)
			return
		}
		r.Header.Set("X-FnGit-Loopback", c.addr)
		r.Header.Del("Authorization")
		var transport http.RoundTripper = s.Transport
		if digest, ok := strings.CutPrefix(route, "/info/lfs/objects/"); ok && r.Method == "GET" && releaseHash.MatchString(digest) {
			transport = blobTransport{s.Transport, &c.pace, digest}
		}
		link.Proxy(c.pace.Git(w, r, route), r, transport, "link", path, "")
	case path == "/api":
		if r.Method != "POST" || r.Header.Get("Origin") != "http://"+c.addr || r.Header.Get("X-FnGit-UI") != "1" {
			http.Error(w, "local console only", 403)
			return
		}
		var in struct {
			taskRequest
			Action, URL, Key, Target, ReplaceID string
			Profile, AccountID                  string
			Generation                          uint64
			Rate                                *int
			Enabled, Models, TCP, Inspect       bool
			TTL                                 int64
			Pin                                 *bool
			Port                                int
			Settings                            *UpdateSettings
			Install                             *installRequest
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			http.Error(w, "配置无效", 400)
			return
		}
		if c.unified {
			switch in.Action {
			case "validate", "connect", "disconnect", "retire-pairing", "status", "forward-add", "forward-toggle", "forward-delete", "forward-list", "share", "revoke", "settings", "suggest-port", "map-port", "device-name", "extension", "extensions-clear", "bandwidth", "diagnose", "update-status", "update-check", "update-download", "update-settings", "update-prepare", "update-handoff", "update-resume":
			default:
				http.Error(w, "不支持的网关操作", 400)
				return
			}
			if strings.HasPrefix(in.Action, "update-") {
				// 更新检查/下载只异步执行，不占用 actions 锁，避免阻塞转发、配对与连接。
				c.updateAPI(w, r, in.Action, in.Settings, in.Install)
				return
			}
		}
		if c.desktop && (in.Action == "diagnose" || in.Action == "forward-probe") {
			var report string
			if in.Action == "forward-probe" {
				report = c.probeForward(r.Context(), in.ID, in.Models)
			} else {
				report = c.diagnose(r.Context(), in.Folder)
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(struct{ Report string }{report})
			return
		}
		// Never hold the control mutex through a long attachment download.
		if in.Action == "release-files" || in.Action == "release-file" {
			c.releaseTransfer(w, r, in.Action, in.Origin, in.Owner, in.Name, in.Tag, in.File, in.Digest)
			return
		}
		c.actions.Lock()
		defer c.actions.Unlock()
		if c.desktop && strings.HasPrefix(in.Action, "task-") {
			c.taskAPI(w, in.Action, in.taskRequest)
			return
		}
		var suggested int
		var redirect string
		var err error
		switch in.Action {
		case "status":
		case "bandwidth":
			if !c.desktop || in.Rate == nil || !link.ValidRate(*in.Rate) {
				err = errors.New("请在桌面端输入 0 或 16 至 1048576 之间的整数")
			} else if c.saveRate(*in.Rate) != nil {
				err = errors.New("无法保存本机限速设置")
			} else {
				c.pace.Set(*in.Rate)
			}
		case "validate":
			value, e := originAt(in.URL, c.base())
			if e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(Status{Origin: value})
			return
		case "catalog":
			c.mu.RLock()
			peer := c.peer
			c.mu.RUnlock()
			if peer == nil || peer.IsClosed() {
				http.Error(w, "请先连接飞牛", 503)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://link/catalog", nil)
			result, e := peer.Transport.RoundTrip(req)
			if e != nil {
				http.Error(w, "无法读取仓库列表", 502)
				return
			}
			defer result.Body.Close()
			if result.StatusCode != 200 {
				http.Error(w, "请检查飞牛应用版本", 502)
				return
			}
			var catalog json.RawMessage
			if json.NewDecoder(http.MaxBytesReader(w, result.Body, 4<<20)).Decode(&catalog) != nil {
				http.Error(w, "仓库列表无效", 502)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write(catalog)
			return
		case "wait-device":
			c.disconnect()
			c.mu.Lock()
			c.waitUntil = time.Now().Add(5 * time.Minute)
			c.mu.Unlock()
		case "connect":
			if (in.Profile != "" || in.AccountID != "") && (!c.unified || !validKey.MatchString(in.Profile) || !userID.MatchString(in.AccountID)) {
				err = errors.New("自动连接的账号记录无效，请断开后重新连接")
				break
			}
			var origin string
			if origin, err = originAt(in.URL, c.base()); err == nil {
				if c.unified && c.desktop && c.ticket == "" && c.pinnedProfile != "" && c.origin == origin && in.Profile == "" {
					// The prior socket could have disappeared before the UI
					// observed it. Retiring a page does not unpin the account.
					in.Profile, in.AccountID = c.pinnedProfile, c.pinnedUID
				}
				c.disconnect()
				c.mu.Lock()
				c.origin = origin
				c.pinnedProfile, c.pinnedUID = in.Profile, in.AccountID
				c.ticket = rand.Text()
				_, port, _ := net.SplitHostPort(c.addr)
				redirect = origin + c.base() + "/#pair=" + port + "." + c.ticket
				c.mu.Unlock()
			}
		case "retire-pairing":
			// A socket may have reconnected while the desktop was opening
			// the official login page. Never interrupt that socket.
			if !c.unified || !c.desktop || c.identityChanged || c.peer != nil || c.generation != in.Generation || c.origin == "" || c.origin != in.URL {
				err = errors.New("连接状态已变化，已取消重新配对")
				break
			}
			c.mu.Lock()
			c.ticket = ""
			c.mu.Unlock()
		case "disconnect":
			c.disconnect()
		case "share", "revoke", "settings":
			err = c.sharePort(r.Context(), link.RuleAction{Action: in.Action, ID: in.ID, Recipient: in.Target, TTL: in.TTL, Name: in.Name, Limit: in.Rate, Pin: in.Pin}, in.Generation)
		case "suggest-port":
			suggested, err = c.suggestPort(in.ID, in.Generation)
		case "map-port":
			err = c.mapPort(r.Context(), in.ID, in.Port, in.Generation, in.ReplaceID)
		case "extension", "extensions-clear":
			err = c.setExtension(in.ID, in.Target, in.Generation, in.Action == "extensions-clear")
		case "device-name", "forward-watch", "watch-clear":
			err = c.setDevice(r.Context(), in.Action, in.Name, in.ID, in.Enabled, in.Generation)
		case "forward-add", "forward-toggle", "forward-delete", "forward-list":
			ctx := r.Context()
			if in.Inspect && in.Action == "forward-list" {
				ctx = context.WithValue(ctx, inspectKey{}, true)
			}
			err = c.changeForward(ctx, in.Action, in.ID, in.Name, in.Target, in.Enabled, in.TCP && c.unified)
			if err == nil && c.desktop && !c.unified && in.Action == "forward-list" {
				c.checkServices()
			}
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
		st := c.status()
		st.Suggested = suggested
		c.forwardStatus(&st)
		json.NewEncoder(w).Encode(struct {
			Status
			Redirect string
		}{st, redirect})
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
	traffic := &meter{ReadWriteCloser: websocket.NetConn(context.Background(), ws, websocket.MessageBinary)}
	ws.SetReadLimit(4 << 20)
	s, err := link.ConnectDesktop(traffic, c.pace.Rate())
	if err != nil {
		return
	}
	defer s.Close()
	headers, err := s.CallHeaders(context.Background(), "/ready", "")
	if err != nil {
		c.mu.Lock()
		if c.ticket == ticket && c.peer == nil {
			c.lastFailure = "飞牛通道握手失败，请检查登录和网络"
		}
		c.mu.Unlock()
		return
	}
	c.actions.Lock()
	c.mu.Lock()
	if ticket != c.ticket || c.peer != nil {
		c.mu.Unlock()
		c.actions.Unlock()
		return
	}
	// Authenticate the namespace before exposing the socket to HTTP/TCP
	// consumers or loading any local forwarding configuration.
	var info link.Directory
	if c.unified {
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		info, err = c.directory(ctx, s)
		cancel()
		if err != nil {
			c.fwd.warning = "暂时无法核对网关账号，等待重新连接。"
			c.actions.Unlock()
			return
		}
		if !c.bindIdentity(info) {
			c.actions.Unlock()
			return
		}
		c.mu.Lock()
	}
	c.peer = s
	c.generation++
	c.setUpdateServer(headers)
	c.traffic = traffic
	if c.paired {
		c.reconnects++
	}
	c.paired = true
	c.mu.Unlock()
	if c.unified {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = c.applyDirectory(ctx, s, info)
		cancel()
	} else {
		_ = c.refreshForwards(context.Background(), s)
	}
	c.actions.Unlock()
	defer func() {
		c.actions.Lock()
		defer c.actions.Unlock()
		c.mu.Lock()
		if c.peer == s {
			c.peer = nil
			c.setUpdateServer(nil)
			c.lastFailure = "配对通道已断开，请检查网络、登录或连接窗口"
			c.traffic = nil
			c.detachQueue()
			c.clearForwardsLocked()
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
	c.setUpdateServer(nil)
	c.detachQueue()
	c.ticket = ""
	c.pinnedProfile, c.pinnedUID, c.identityChanged = "", "", false
	c.paired = false
	c.traffic = nil
	c.reconnects = 0
	c.lastFailure = ""
	c.offer = ""
	c.waitUntil = time.Time{}
	c.origin = ""
	c.clearForwardsLocked()
	c.clearLocked()
	c.mu.Unlock()
	if s != nil {
		go s.Close()
	}
}
func (c *Client) Close() {
	c.actions.Lock()
	c.disconnect()
	c.actions.Unlock()
	c.closeUpdates()
	c.workers.Wait()
}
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
			// Some HTTP services reply while the client is still uploading. On
			// persistent HTTP/1 connections net/http otherwise drains the tail
			// of the request before flushing, racing the proxy's request writer.
			if r.ContentLength != 0 && r.ProtoMajor == 1 {
				if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
					http.Error(w, "streaming request unavailable", http.StatusInternalServerError)
					return
				}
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
	if c.unified && r.URL.Path == "/check" && r.Method == "POST" {
		id := r.Header.Get(link.ShareHeader)
		c.mu.RLock()
		run := c.fwd.live[id]
		c.mu.RUnlock()
		if run == nil || run.ctx.Err() != nil {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(run.ctx, cancel)()
		w.Header().Set("X-FnGit-Reach", link.Reachable(ctx, run.target, run.tcp))
		w.WriteHeader(204)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/f/") || c.unified && (strings.HasPrefix(r.URL.Path, "/web/") || strings.HasPrefix(r.URL.Path, "/tcp/")) {
		id, _ := link.ForwardPath(r.URL.Path)
		if id == r.Header.Get(link.ShareHeader) {
			c.provideForward(w, r)
			return
		}
	}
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
