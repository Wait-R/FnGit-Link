package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fngitlink/internal/link"
)

type peerDevice struct {
	uid, alias, fallback, transport string
}

func (d peerDevice) name() string {
	if d.alias != "" {
		return d.alias
	}
	return d.fallback
}

func (g *Gateway) trackDevice(uid string, s *link.Socket, transport string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.devices[s] = peerDevice{uid: uid, fallback: "网关-" + rand.Text()[:5], transport: transport}
}

type registration struct {
	owner   *link.Socket
	service link.Listing
}

// This per-account namespace is independent of LAN addresses and FN Connect
// hostnames. It is never an authentication token. An authenticated tunnel is
// required even when the route ID and profile are both known.
func (g *Gateway) profileID(uid string) (string, error) {
	defer g.locks.take("profile/"+uid, true, false)()
	dir := filepath.Join(g.root, uid)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	file := filepath.Join(dir, ".forward-id")
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		id := rand.Text()
		return id, os.WriteFile(file, []byte(id), 0600)
	}
	if err != nil || !keyPattern.Match(b) {
		return "", os.ErrInvalid
	}
	return string(b), nil
}

// These endpoints are only reachable from the paired desktop multiplexer.
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, uid string, s *link.Socket) {
	path := r.URL.Path
	if g.ports != nil && g.prepareShares(uid) != nil {
		http.Error(w, "端口配置不可读", 503)
		return
	}
	if g.ports != nil && path == "/forward-share" {
		g.shareAPI(w, r, uid, true)
		return
	}
	if path == "/forward-list" && r.Method == "GET" {
		id, err := g.profileID(uid)
		if err != nil {
			http.Error(w, "profile unavailable", 500)
			return
		}
		info := link.Directory{UID: uid, Profile: id, Services: []link.Listing{}}
		alias := r.Header.Get("X-FnGit-Device")
		if !link.ValidAlias(alias) {
			http.Error(w, "invalid alias", 400)
			return
		}
		g.mu.Lock()
		self := g.devices[s]
		self.alias = alias
		g.devices[s] = self
		counts := map[*link.Socket]int{}
		if g.ports != nil {
			info.Rules = true
			if r.Header.Get("X-FnGit-Inspect") == "1" {
				g.checkVisible(uid)
			}
			view := g.sharedView(uid)
			info.Username = view.Username
			info.Inactive = view.Inactive
			info.Outgoing = view.Outgoing
			info.Services = append(info.Services, view.Received...)
			for _, p := range g.ports[uid] {
				if p.Enabled {
					item := link.Listing{ID: p.ID, Name: p.Name, Device: "飞牛 NAS", NAS: true, TCP: p.TCP}
					item.Info = g.ownerInfo(uid, p.ID, &item.Name, true)
					info.Services = append(info.Services, item)
				}
			}
		}
		for key, row := range g.forwards {
			if strings.HasPrefix(key, uid+"/") && !row.owner.IsClosed() {
				item := row.service
				item.Device = g.devices[row.owner].name()
				if g.ports != nil {
					item.Info = g.ownerInfo(uid, item.ID, &item.Name, true)
				}
				info.Services = append(info.Services, item)
				counts[row.owner]++
			}
		}
		for peer, d := range g.devices {
			if d.uid == uid && !peer.IsClosed() {
				info.Devices = append(info.Devices, link.Device{Name: d.name(), Local: peer == s, Services: counts[peer], Transport: d.transport})
			}
		}
		g.mu.Unlock()
		sort.Slice(info.Devices, func(i, j int) bool {
			a, b := info.Devices[i], info.Devices[j]
			if a.Local != b.Local {
				return a.Local
			}
			return a.Name < b.Name
		})
		sort.Slice(info.Services, func(i, j int) bool { return info.Services[i].ID < info.Services[j].ID })
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(info)
		return
	}
	web := g.ports != nil && strings.HasPrefix(path, "/web/")
	tcp := g.ports != nil && strings.HasPrefix(path, "/tcp/")
	if web || tcp || strings.HasPrefix(path, "/f/") {
		id, rest := link.ForwardPath(path)
		if !keyPattern.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		owner, source := uid, id
		var grant context.Context
		var fromNAS, shared, grantedTCP bool
		g.mu.Lock()
		if g.ports != nil {
			if v, run, ok := g.sharedRoute(uid, id); ok {
				owner, source, grant, fromNAS, shared, grantedTCP = v.From, v.Source, run, v.NAS, true, v.TCP
			}
		}
		row := g.forwards[owner+"/"+source]
		local := g.localByID(owner, source)
		var traffic *link.Traffic
		if g.ports != nil && (local != nil && local.Enabled && local.TCP == tcp || row.owner != nil && row.service.TCP == tcp) {
			traffic = &g.meter(owner, source).traffic
		}
		g.mu.Unlock()
		if shared {
			if fromNAS != (local != nil) || tcp != grantedTCP {
				http.Error(w, "该连接不可用", 503)
				return
			}
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			defer context.AfterFunc(grant, cancel)()
			r = r.WithContext(ctx)
			// 接收者只使用分配给自己的地址，转发前替换路径里的服务标识。
			prefix := strings.SplitN(path, "/", 3)[1]
			raw := r.URL.EscapedPath()
			r.URL.Path = "/" + prefix + "/" + source + rest
			r.URL.RawPath = strings.Replace(raw, "/"+id, "/"+source, 1)
			if !web && !tcp {
				w = &aliasWriter{ResponseWriter: w, source: source, alias: id}
			}
		}
		if traffic != nil {
			var done func()
			w, r, done = traffic.Track(w, r, &g.pace, tcp)
			defer done()
		}
		if local != nil && local.TCP == tcp {
			if tcp {
				local.serveTCP(w, r)
			} else {
				local.serve(g.pace.Forward(w, r), r, web)
			}
			return
		}
		peer := row.owner
		if peer == nil || peer.IsClosed() || tcp != row.service.TCP {
			http.Error(w, "服务不在线或当前账号无权使用", 503)
			return
		}
		if tcp {
			link.AcceptTCP(w, r, peer, source, "")
			return
		}
		if web {
			link.RelayWebsite(g.pace.Forward(w, r), r, peer.Transport, source)
			return
		}
		link.Proxy(g.pace.Forward(w, r), r, peer.Transport, "link", "/f/"+source+rest, source)
		return
	}
	id := r.Header.Get(link.ShareHeader)
	if !keyPattern.MatchString(id) || r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	key := uid + "/" + id
	switch path {
	case "/forward-register":
		var meta link.Listing
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&meta) != nil || meta.ID != id || !link.ValidLabel(meta.Name) {
			http.Error(w, "invalid service", 400)
			return
		}
		if g.ports != nil {
			defer g.locks.take("ports/"+uid, true, false)()
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.localByID(uid, id) != nil || g.access != nil && g.access.Grants[id].To == uid {
			http.Error(w, "already published", 409)
			return
		}
		other := g.forwards[key].owner
		if other != nil && other != s && !other.IsClosed() {
			http.Error(w, "already published", 409)
			return
		}
		if (other == nil || other.IsClosed()) && g.onlineCount(uid) >= link.MaxForwards {
			http.Error(w, "service limit", 429)
			return
		}
		meta.Device = ""
		meta.Info = nil
		meta.NAS = false
		meta.SharedBy = ""
		if g.ports == nil {
			meta.TCP = false
		}
		g.forwards[key] = registration{s, meta}
	case "/forward-stop", "/forward-delete":
		if path == "/forward-delete" && g.ports == nil {
			http.NotFound(w, r)
			return
		}
		if g.ports != nil {
			defer g.locks.take("ports/"+uid, true, false)()
		}
		g.mu.Lock()
		if path == "/forward-delete" && (g.localByID(uid, id) != nil || g.forwards[key].owner != nil && g.forwards[key].owner != s) {
			g.mu.Unlock()
			http.Error(w, "只能移除本机发布的端口", 403)
			return
		}
		if path == "/forward-delete" && !g.forgetGrants(uid, id, false) {
			g.mu.Unlock()
			http.Error(w, "未能撤销分享", 500)
			return
		}
		if path == "/forward-delete" {
			delete(g.meters, key)
		}
		if g.forwards[key].owner == s {
			if m := g.meters[key]; m != nil {
				m.peer = nil
				m.reach = ""
				m.checked = time.Time{}
			}
			delete(g.forwards, key)
		}
		g.mu.Unlock()
	default:
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
