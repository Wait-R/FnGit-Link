package gateway

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, uid string, s *link.Socket, admin bool) {
	path := r.URL.Path
	if g.ports != nil && g.loadPorts(uid) != nil {
		http.Error(w, "端口配置不可读", 503)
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
		if admin {
			for _, p := range g.ports[uid] {
				if p.Enabled {
					info.Services = append(info.Services, link.Listing{ID: p.ID, Name: p.Name, Device: "飞牛 NAS", NAS: true})
				}
			}
		}
		for key, row := range g.forwards {
			if strings.HasPrefix(key, uid+"/") && !row.owner.IsClosed() {
				item := row.service
				item.Device = g.devices[row.owner].name()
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
	if web || strings.HasPrefix(path, "/f/") {
		id, rest := link.ForwardPath(path)
		if !keyPattern.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		g.mu.Lock()
		peer := g.forwards[uid+"/"+id].owner
		local := g.localByID(uid, id)
		g.mu.Unlock()
		if local != nil && admin {
			local.serve(g.pace.Forward(w, r), r, web)
			return
		}
		if peer == nil || peer.IsClosed() {
			http.Error(w, "服务不在线或当前账号无权使用", 503)
			return
		}
		if web {
			link.RelayWebsite(g.pace.Forward(w, r), r, peer.Transport, id)
			return
		}
		link.Proxy(g.pace.Forward(w, r), r, peer.Transport, "link", "/f/"+id+rest, id)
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
		if g.localByID(uid, id) != nil {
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
		meta.NAS = false
		g.forwards[key] = registration{s, meta}
	case "/forward-stop":
		g.mu.Lock()
		if g.forwards[key].owner == s {
			delete(g.forwards, key)
		}
		g.mu.Unlock()
	default:
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
