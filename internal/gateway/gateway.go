package gateway

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"fngitlink/internal/link"

	"github.com/coder/websocket"
	"github.com/go-git/go-billy/v6/osfs"
	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/backend"
	"github.com/go-git/go-git/v6/plumbing/transport"
)

//go:embed gateway.html
var legacyPage string

//go:embed pairing.js
var pairing string

var dashboard = []byte(strings.Replace(legacyPage, "/*__PAIRING__*/", pairing, 1))
var uidPattern = regexp.MustCompile("^[1-9][0-9]{0,9}$")
var keyPattern = regexp.MustCompile("^[A-Z2-7]{26}$")

type Gateway struct {
	access        *permissions
	meters        map[string]*ruleMeter
	checks        chan struct{}
	ports         map[string][]*localPort // 仅独立网关启用，按飞牛账号隔离
	pace          link.Pacer
	location      *Location
	syncSlots     chan struct{}
	syncRuns      map[string]*syncActivity
	syncRemote    func(string, string) *gitHubRemote
	syncKeyMu     sync.Mutex
	helpers       downloads
	helpersMu     sync.RWMutex
	serverVersion string
	desktop       *desktopManager
	root          string
	gitBin        string
	mu            sync.Mutex
	rooms         map[string]*link.Socket
	devices       map[*link.Socket]peerDevice
	forwards      map[string]registration
	locks         lockTable
	stats         statsCache
	sessions      map[string]*channel
}

func New(root string) *Gateway {
	g := NewEmbedded(root)
	g.gitBin = systemGit()
	return g
}

// NewEmbedded selects the self-contained fallback for systems without Git.
func NewEmbedded(root string) *Gateway {
	g := &Gateway{root: root, syncSlots: make(chan struct{}, 2), devices: make(map[*link.Socket]peerDevice), forwards: make(map[string]registration), rooms: make(map[string]*link.Socket), sessions: make(map[string]*channel)}
	g.loadBandwidth()
	return g
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	uid := r.Header.Get("X-Trim-Userid")
	if !uidPattern.MatchString(uid) || len(r.Header.Values("X-Trim-Userid")) != 1 {
		http.Error(w, "请从飞牛桌面登录并打开应用。", 401)
		return
	}
	base := link.Base
	if g.ports != nil {
		base = link.GatewayBase
		if len(r.Header.Values("X-Trim-Isadmin")) > 1 {
			problem(w, 403, "身份重复")
			return
		}
		if !g.identity(r, uid) {
			problem(w, 503, "账号配置不可用，请核对安装向导和数据目录")
			return
		}
	}
	path := strings.TrimPrefix(r.URL.Path, base)
	if r.URL.Path == path {
		http.NotFound(w, r)
		return
	}
	switch {
	case g.ports != nil && path != "/link" && !strings.HasPrefix(path, "/bridge/"):
		g.portal(w, r, uid, path)
	case r.Method == "GET" && (path == "" || path == "/"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self' ws://127.0.0.1:*; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
		w.Write(dashboard)
	case r.Method == "GET" && path == "/v1/session":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("FnGit Link ready"))
	case r.Method == "GET" && path == "/link":
		if !g.acceptHandshake(r, uid) {
			http.Error(w, "Invalid or expired connection ticket", http.StatusForbidden)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"fngit-v1"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		s, err := link.Connect(c, false)
		if err != nil {
			return
		}
		g.servePeer(uid, s, "ws")
	case r.Method == "POST" && strings.HasPrefix(path, "/bridge/"):
		g.bridge(w, r, uid, strings.TrimPrefix(path, "/bridge/"))
	case path == "/meta" && r.Method == "GET":
		g.repo(w, r, uid, path)
	case path == "/v1/helpers" || strings.HasPrefix(path, "/v1/helpers/"):
		g.serveHelpers(w, r, path)
	case path == "/v1/bandwidth":
		g.bandwidth(w, r)
	case path == "/v1/location":
		g.locationAPI(w, r)
	case path == "/v1/storage":
		g.transferStorage(w, r, uid)
	case path == "/v1/upload":
		g.uploadPart(w, r, uid)
	case path == "/v1/asset":
		g.asset(w, r, uid)
	case path == "/v1/sync":
		g.configureSync(w, r, uid)
	case path == "/workspace.js" || path == "/workspace.css" || strings.HasPrefix(path, "/v1/"):
		g.workspace(w, r, uid, path)
	case strings.HasPrefix(path, "/git/"):
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Mode") != "" {
			http.Error(w, "Git clients only", 403)
			return
		}
		g.repo(w, r, uid, path)
	default:
		http.NotFound(w, r)
	}
}

func (g *Gateway) servePeer(uid string, s *link.Socket, transport string) {
	g.trackDevice(uid, s, transport)
	var published string
	defer func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.devices, s)
		for k, row := range g.forwards {
			if row.owner == s {
				if m := g.meters[k]; m != nil {
					m.peer = nil
					m.checked = time.Time{}
				}
				delete(g.forwards, k)
			}
		}
		if g.rooms[published] == s {
			delete(g.rooms, published)
		}
	}()
	timer := time.AfterFunc(12*time.Hour, func() { _ = s.Close() })
	defer timer.Stop()
	s.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/ready" {
			w.Header().Set("X-FnGit-Transport", transport)
			if version := g.releaseVersion(); version != "" {
				w.Header().Set("X-FnGit-Version", version)
			}
			w.Header().Set("X-FnGit-Bulk-KiB", strconv.Itoa(g.pace.Rate()))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/forward-") || strings.HasPrefix(r.URL.Path, "/f/") || g.ports != nil && (strings.HasPrefix(r.URL.Path, "/web/") || strings.HasPrefix(r.URL.Path, "/tcp/")) {
			g.forward(w, r, uid, s)
			return
		}
		if g.ports != nil {
			http.NotFound(w, r)
			return
		}
		key := r.Header.Get(link.ShareHeader)
		// Desktop attachments are read-only and use the authenticated peer UID.
		if r.Method == "GET" && r.URL.Path == "/release-files" {
			g.releaseFiles(w, r, uid)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/release-file" {
			if !objectID.MatchString(r.URL.Query().Get("digest")) {
				problem(w, 400, "缺少附件校验值")
				return
			}
			g.asset(w, r, uid)
			return
		}
		if r.URL.Path == "/catalog" && r.Method == http.MethodGet {
			g.workspace(w, r, uid, "/v1/repositories")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/git/") {
			g.repo(w, r, uid, r.URL.Path)
			return
		}
		if !keyPattern.MatchString(key) {
			http.Error(w, "invalid key", 403)
			return
		}
		room := uid + "/" + key
		g.mu.Lock()
		peer := g.rooms[room]
		if r.Method == "POST" && r.URL.Path == "/publish" {
			defer g.mu.Unlock()
			if peer != nil && peer != s && !peer.IsClosed() {
				http.Error(w, "busy", 409)
				return
			}
			if g.rooms[published] == s {
				delete(g.rooms, published)
			}
			published = room
			g.rooms[room] = s
			w.WriteHeader(204)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/unpublish" {
			if peer == s {
				delete(g.rooms, room)
			}
			g.mu.Unlock()
			w.WriteHeader(204)
			return
		}
		g.mu.Unlock()
		if peer == nil || peer == s || peer.IsClosed() {
			http.Error(w, "service offline", 503)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/check" {
			w.WriteHeader(204)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/use/") {
			http.NotFound(w, r)
			return
		}
		link.Proxy(g.pace.Forward(w, r), r, peer.Transport, "link", strings.TrimPrefix(r.URL.Path, "/use"), key)
	}))
}

// The NAS identity always comes from the verified gateway connection.
func (g *Gateway) repo(w http.ResponseWriter, r *http.Request, uid, path string) {
	owner, name, route, valid := link.GitPath(path)
	if path == "/meta" {
		name, route, valid = "probe", "/meta", true
	}
	if !valid {
		http.NotFound(w, r)
		return
	}
	w = g.pace.Git(w, r, route)
	if strings.HasPrefix(route, "/info/lfs/") {
		g.lfs(w, r, uid, owner, name, route)
		return
	}
	switch route {
	case "/info/refs":
		if r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
	case "/git-upload-pack", "/git-receive-pack":
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
	case "/meta":
		if path != "/meta" {
			http.NotFound(w, r)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	legacy := owner == ""
	if legacy {
		owner = uid
	}
	root := filepath.Join(g.root, owner)
	dir := filepath.Join(root, name+".git")
	if _, e := os.Lstat(dir); name == "probe" && legacy && os.IsNotExist(e) {
		unlock := g.lockRepo(uid, name, true)
		err := ensureProbe(root)
		unlock()
		if err != nil {
			http.Error(w, "仓库读取失败", 500)
			return
		}
	}
	defer g.lockRepo(owner, name, route == "/git-receive-pack")()
	role := roleFor(dir, owner, uid)
	if role == "" {
		http.NotFound(w, r)
		return
	}
	info, err := readInfo(dir)
	if err != nil || info.State == "trash" {
		http.NotFound(w, r)
		return
	}
	if (info.State == "archived" || !canPush(role) || (info.Protected && g.gitBin == "")) && (route == "/git-receive-pack" || (route == "/info/refs" && r.URL.Query().Get("service") == "git-receive-pack")) {
		http.Error(w, "Repository archived or read-only", 403)
		return
	}
	if path == "/meta" {
		g.metadata(w, dir, uid)
		return
	}
	req := r.Clone(r.Context())
	req.URL.Path = "/" + name + ".git" + route
	req.URL.RawPath = ""
	req.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	req.Header = make(http.Header)
	for _, name := range []string{"Git-Protocol", "Content-Type", "Content-Encoding"} {
		if value := r.Header.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}
	// Authentication has already completed on the local fnOS gateway socket.
	if g.gitBin != "" {
		g.nativeGit(w, req, dir, route, info)
		return
	}
	req.Header.Set("Authorization", "FnOS UID-"+uid)
	b := backend.New(transport.NewFilesystemLoader(osfs.New(root), false))
	b.ServeHTTP(w, req)
}

type Ref struct{ Name, Commit, Message string }

func (g *Gateway) metadata(w http.ResponseWriter, dir, uid string) {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		http.Error(w, "仓库读取失败", 500)
		return
	}
	defer repo.Close()
	branches, err := repo.Branches()
	if err != nil {
		http.Error(w, "分支读取失败", 500)
		return
	}
	defer branches.Close()
	list := make([]Ref, 0)
	for len(list) < 30 {
		ref, err := branches.Next()
		if err != nil {
			break
		}
		item := Ref{Name: ref.Name().Short(), Commit: ref.Hash().String()}
		if c, err := repo.CommitObject(ref.Hash()); err == nil {
			item.Message = strings.SplitN(c.Message, "\n", 2)[0]
			if len(item.Message) > 300 {
				item.Message = item.Message[:300]
			}
		}
		list = append(list, item)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"uid": uid, "branches": list})
}
