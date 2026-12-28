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
	if path == "/forward-list" && r.Method == "GET" {
		id, err := g.profileID(uid)
		if err != nil {
			http.Error(w, "profile unavailable", 500)
			return
		}
		info := link.Directory{UID: uid, Profile: id, Services: []link.Listing{}}
		g.mu.Lock()
		for key, row := range g.forwards {
			if strings.HasPrefix(key, uid+"/") && !row.owner.IsClosed() {
				info.Services = append(info.Services, row.service)
			}
		}
		g.mu.Unlock()
		sort.Slice(info.Services, func(i, j int) bool { return info.Services[i].ID < info.Services[j].ID })
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(info)
		return
	}
	if strings.HasPrefix(path, "/f/") {
		id, rest := link.ForwardPath(path)
		if !keyPattern.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		g.mu.Lock()
		peer := g.forwards[uid+"/"+id].owner
		g.mu.Unlock()
		if peer == nil || peer.IsClosed() {
			http.Error(w, "FnGit Link: service offline", 503)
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
		g.mu.Lock()
		defer g.mu.Unlock()
		other := g.forwards[key].owner
		if other != nil && other != s && !other.IsClosed() {
			http.Error(w, "already published", 409)
			return
		}
		count := 0
		for k := range g.forwards {
			if strings.HasPrefix(k, uid+"/") {
				count++
			}
		}
		if other == nil && count >= link.MaxForwards {
			http.Error(w, "service limit", 429)
			return
		}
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
