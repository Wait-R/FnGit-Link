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
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.KeepAliveInterval = 18 * time.Second
	cfg.ConnectionWriteTimeout = 45 * time.Second
	cfg.StreamOpenTimeout = 15 * time.Second
	cfg.StreamCloseTimeout = 15 * time.Second
	cfg.MaxStreamWindowSize = 2 << 20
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
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://link"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set(ShareHeader, key)
	resp, err := s.Transport.RoundTrip(req)
	if err != nil {
		return errors.New("飞牛连接已中断，请重新连接")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return errors.New("服务未上线或配对密钥不正确，请检查两端账号和连接状态")
	}
	return nil
}

var LocalTransport = &http.Transport{
	DialContext:        (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	DisableCompression: true, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
	ResponseHeaderTimeout: 15 * time.Minute,
}

// Proxy never accepts the target host from an inbound request. The only possible
// network destinations are a multiplexed peer or the provider's chosen loopback port.
func Proxy(w http.ResponseWriter, r *http.Request, tr http.RoundTripper, host, path, key string) {
	if r.Method == http.MethodConnect || r.Header.Get("Upgrade") != "" || r.URL.IsAbs() || !strings.HasPrefix(path, "/") {
		http.Error(w, "Only origin-form HTTP requests are supported", 400)
		return
	}
	(&httputil.ReverseProxy{
		Transport: tr, FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = &url.URL{Scheme: "http", Host: host, Path: path, RawQuery: r.URL.RawQuery}
			if path == r.URL.Path {
				p.Out.URL.RawPath = r.URL.RawPath
			}
			p.Out.Host = host
			for _, k := range []string{"Cookie", "Referer", "Origin", "X-Trim-Userid", "X-Trim-Username", "X-Trim-Isadmin", ShareHeader} {
				p.Out.Header.Del(k)
			}
			for k := range p.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-trim-") {
					p.Out.Header.Del(k)
				}
			}
			if key != "" {
				p.Out.Header.Set(ShareHeader, key)
			}
		},
		ModifyResponse: func(res *http.Response) error {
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
