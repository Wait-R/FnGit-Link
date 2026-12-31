// Package link carries a small set of HTTP routes over an authenticated browser socket.
package link

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

const Base = "/app/fngitlink"
const Repo = "/git/probe.git"
const ShareHeader = "X-Fngit-Share"

type Socket struct {
	*yamux.Session
	Transport *http.Transport
}

func Connect(c *websocket.Conn, client bool) (*Socket, error) {
	wrap := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
	c.SetReadLimit(4 << 20)
	return ConnectStream(wrap, client)
}

// ConnectStream runs the same Git and HTTP multiplexer on either verified transport.
func ConnectStream(wrap io.ReadWriteCloser, client bool) (*Socket, error) {
	return connectStream(wrap, client, false)
}

// 低速桌面连接减少接收预读，避免旧版飞牛在限速生效前一次填满 2 MiB 窗口。
func ConnectDesktop(wrap io.ReadWriteCloser, rate int) (*Socket, error) {
	return connectStream(wrap, true, rate > 0 && rate <= 512)
}
func connectStream(wrap io.ReadWriteCloser, client, narrow bool) (*Socket, error) {
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.KeepAliveInterval = 18 * time.Second
	cfg.ConnectionWriteTimeout = 45 * time.Second
	cfg.StreamOpenTimeout = 15 * time.Second
	cfg.StreamCloseTimeout = 15 * time.Second
	cfg.MaxStreamWindowSize = 2 << 20
	if narrow {
		cfg.MaxStreamWindowSize = 256 << 10
	}
	open := yamux.Server
	if client {
		open = yamux.Client
	}
	s, err := open(wrap, cfg)
	if err != nil {
		wrap.Close()
		return nil, err
	}
	tr := &http.Transport{DisableCompression: true, DisableKeepAlives: true, ResponseHeaderTimeout: 15 * time.Minute,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "link:80" {
				return nil, errors.New("invalid service")
			}
			return s.Open()
		}}
	return &Socket{s, tr}, nil
}
func (s *Socket) Serve(h http.Handler) {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 15 * time.Second, MaxHeaderBytes: 65536}
	_ = srv.Serve(s.Session)
	_ = srv.Close()
	_ = s.Close()
}
func (s *Socket) Call(ctx context.Context, path, key string) error {
	_, err := s.CallHeaders(ctx, path, key)
	return err
}

// CallHeaders 保留握手响应头，让客户端识别本次配对的服务端版本。
func (s *Socket) CallHeaders(ctx context.Context, path, key string) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://link"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(ShareHeader, key)
	resp, err := s.Transport.RoundTrip(req)
	if err != nil {
		return nil, errors.New("飞牛连接已中断，请重新连接")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return nil, errors.New("服务未上线或配对密钥不正确，请检查两端账号和连接状态")
	}
	return resp.Header, nil
}

var LocalTransport = &http.Transport{
	DialContext:        (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	DisableCompression: true, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
	ResponseHeaderTimeout: 15 * time.Minute,
}

// Proxy never accepts the target host from an inbound request. The only possible
// network destinations are a multiplexed peer or the provider's chosen loopback port.
func Proxy(w http.ResponseWriter, r *http.Request, tr http.RoundTripper, host, path, key string) {
	proxy(w, r, tr, host, path, key, "")
}

// 仅提供端需要在固定链接与本机服务的根路径之间转换。
func ProxyService(w http.ResponseWriter, r *http.Request, host string) {
	id, path := ForwardPath(r.URL.Path)
	proxy(w, r, LocalTransport, host, path, "", "/f/"+id)
}

func proxy(w http.ResponseWriter, r *http.Request, tr http.RoundTripper, host, path, key, mount string) {
	if r.Method == http.MethodConnect || r.Header.Get("Upgrade") != "" || r.URL.IsAbs() || !strings.HasPrefix(path, "/") {
		http.Error(w, "Only origin-form HTTP requests are supported", 400)
		return
	}
	// 即使调用方还没传完请求体，也要允许上游先发回首块结果。
	if r.ProtoMajor == 1 && r.ContentLength != 0 && (mount != "" || key != "") {
		_ = http.NewResponseController(w).EnableFullDuplex()
	}
	target := url.URL{Scheme: "http", Host: host, Path: path, RawQuery: r.URL.RawQuery, ForceQuery: r.URL.ForceQuery}
	if mount != "" {
		target.RawPath = strings.TrimPrefix(r.URL.EscapedPath(), mount)
	} else if path == r.URL.Path {
		target.RawPath = r.URL.RawPath
	}
	(&httputil.ReverseProxy{
		Transport: tr, FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = &target
			p.Out.Host = host
			if mount != "" && (strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") ||
				strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/api/chat") || strings.HasPrefix(path, "/api/generate")) {
				p.Out.Header.Set("Accept-Encoding", "identity")
			}
			for _, k := range []string{"Cookie", "Referer", "Origin", "X-Trim-Userid", "X-Trim-Username", "X-Trim-Isadmin", ShareHeader} {
				p.Out.Header.Del(k)
			}
			for k := range p.Out.Header {
				lower := strings.ToLower(k)
				if strings.HasPrefix(lower, "x-trim-") || (mount != "" && (strings.HasPrefix(lower, "x-fngit-") || strings.HasPrefix(lower, "x-forwarded-") || lower == "x-real-ip")) {
					p.Out.Header.Del(k)
				}
			}
			if key != "" {
				p.Out.Header.Set(ShareHeader, key)
			}
		},
		ModifyResponse: func(res *http.Response) error {
			if mount != "" && r.Method != "HEAD" {
				prepareStream(r.Context(), res, 15*time.Second)
			}
			if mount != "" && res.StatusCode >= 300 && res.StatusCode < 400 {
				serviceLocation(res.Header, &target, mount)
			}
			res.Header.Del("Set-Cookie")
			res.Header.Del("Clear-Site-Data")
			res.Header.Del("Service-Worker-Allowed")
			res.Header.Del("Access-Control-Allow-Origin")
			res.Header.Set("X-Content-Type-Options", "nosniff")
			res.Header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "FnGit Link: service offline or request interrupted", http.StatusBadGateway)
		},
	}).ServeHTTP(w, r)
}
func LocalOnly(r *http.Request, addr string) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback() && r.Host == addr && !r.URL.IsAbs()
}
func NoBrowser(r *http.Request) bool {
	return r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Mode") == "" && r.Header.Get("Referer") == ""
}
