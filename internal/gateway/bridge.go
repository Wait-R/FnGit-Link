package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"fngitlink/internal/link"
)

const maxBatch = 512 << 10

// A ticket is issued only to the authenticated page. It is either consumed
// once during WebSocket upgrade, or used for one bounded HTTP session.
type channel struct {
	uid, origin     string
	admin           bool
	expires         time.Time
	pipe            net.Conn
	readMu, writeMu sync.Mutex
}

func pageOrigin(r *http.Request) (string, bool) {
	raw := r.Header.Get("X-FnGit-Origin")
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || raw != u.Scheme+"://"+u.Host || len(r.Header.Values("X-FnGit-Origin")) != 1 {
		return "", false
	}
	// The custom request header requires a same-origin fetch. This service
	// never grants a cross-origin preflight. Some reverse proxies omit Origin.
	if origin := r.Header.Get("Origin"); (origin != "" && origin != raw) || len(r.Header.Values("Origin")) > 1 {
		return "", false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return "", false
	}
	return raw, true
}

func (g *Gateway) acceptHandshake(r *http.Request, uid string) bool {
	values := strings.Split(strings.Join(r.Header.Values("Sec-WebSocket-Protocol"), ","), ",")
	if len(values) != 2 || strings.TrimSpace(values[0]) != "fngit-v1" {
		return false
	}
	id := strings.TrimSpace(values[1])
	if !keyPattern.MatchString(id) || len(r.Header.Values("Origin")) != 1 {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.sessions[id]
	if c == nil || c.uid != uid || c.pipe != nil || c.origin != r.Header.Get("Origin") || !time.Now().Before(c.expires) {
		return false
	}
	delete(g.sessions, id)
	// fnOS may change Host on its internal Unix socket. Recover the public
	// authority from the UID-bound ticket, never from X-Forwarded-Host.
	origin, _ := url.Parse(c.origin)
	r.Host = origin.Host
	return true
}

func (g *Gateway) drop(id string, c *channel) {
	g.mu.Lock()
	if g.sessions[id] == c {
		delete(g.sessions, id)
	}
	g.mu.Unlock()
	if c.pipe != nil {
		_ = c.pipe.Close()
	}
}

func (g *Gateway) bridge(w http.ResponseWriter, r *http.Request, uid, operation string) {
	origin, ok := pageOrigin(r)
	if !ok {
		http.Error(w, "Open from the fnOS page", 403)
		return
	}
	if operation == "ticket" || operation == "open" {
		c := &channel{uid: uid, origin: origin, admin: isAdmin(r), expires: time.Now().Add(30 * time.Second)}
		id := rand.Text()
		g.mu.Lock()
		count := 0
		for _, v := range g.sessions {
			if v.uid == uid {
				count++
			}
		}
		if count >= 16 || len(g.sessions) >= 256 {
			g.mu.Unlock()
			http.Error(w, "Too many connections", 429)
			return
		}
		var server net.Conn
		if operation == "open" {
			server, c.pipe = net.Pipe()
		}
		g.sessions[id] = c
		g.mu.Unlock()
		if server == nil {
			time.AfterFunc(time.Until(c.expires), func() { g.drop(id, c) })
		} else {
			s, err := link.ConnectStream(server, false)
			if err != nil {
				g.drop(id, c)
				http.Error(w, "Cannot start channel", 500)
				return
			}
			go func() {
				defer g.drop(id, c)
				g.servePeer(uid, s, "http")
			}()
		}
		u, _ := url.Parse(origin)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": id, "hostChanged": !strings.EqualFold(r.Host, u.Host)})
		return
	}
	id := r.Header.Get("X-FnGit-Channel")
	g.mu.Lock()
	c := g.sessions[id]
	g.mu.Unlock()
	if c == nil || c.uid != uid || c.pipe == nil || c.origin != origin || len(r.Header.Values("X-FnGit-Channel")) != 1 {
		http.Error(w, "Channel expired", 403)
		return
	}
	// HTTP 备用通道每批请求都重新经过飞牛。身份权限变化后必须重新配对。
	if g.ports != nil && c.admin != isAdmin(r) {
		g.drop(id, c)
		http.Error(w, "账号权限已变化，请重新连接", 403)
		return
	}
	// 访问端断开时，正在等待数据的长轮询也一起结束。丢失的批次不可以重放。
	if g.ports != nil && (operation == "recv" || operation == "send") {
		defer context.AfterFunc(r.Context(), func() { g.drop(id, c) })()
	}
	switch operation {
	case "close":
		g.drop(id, c)
		w.WriteHeader(http.StatusNoContent)
	case "send":
		if !c.writeMu.TryLock() {
			http.Error(w, "Concurrent write", 409)
			return
		}
		defer c.writeMu.Unlock()
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBatch))
		if err != nil || len(data) == 0 {
			http.Error(w, "Invalid batch", 400)
			return
		}
		_ = c.pipe.SetWriteDeadline(time.Now().Add(20 * time.Second))
		if _, err = c.pipe.Write(data); err != nil {
			g.drop(id, c)
			http.Error(w, "Channel interrupted", 410)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "recv":
		if !c.readMu.TryLock() {
			http.Error(w, "Concurrent read", 409)
			return
		}
		defer c.readMu.Unlock()
		// Poll only while the browser is attached. Never retry an ambiguous
		// transfer: a partial or duplicated byte stream must be disconnected.
		data := make([]byte, maxBatch)
		_ = c.pipe.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, err := c.pipe.Read(data)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			http.Error(w, "Channel interrupted", 410)
			return
		}
		_ = c.pipe.SetReadDeadline(time.Now().Add(2 * time.Millisecond))
		for n < len(data) {
			m, e := c.pipe.Read(data[n:])
			n += m
			if e != nil || m == 0 {
				break
			}
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		if _, err = w.Write(data[:n]); err != nil {
			g.drop(id, c)
		}
	default:
		http.NotFound(w, r)
	}
}
