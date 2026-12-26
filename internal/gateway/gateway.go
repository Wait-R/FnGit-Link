package gateway

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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
var dashboard []byte
var uidPattern = regexp.MustCompile("^[1-9][0-9]{0,9}$")
var keyPattern = regexp.MustCompile("^[A-Z2-7]{26}$")

type Gateway struct {
	root  string
	mu    sync.Mutex
	rooms map[string]*link.Socket
	repos sync.Map
}

func New(root string) *Gateway { return &Gateway{root: root, rooms: make(map[string]*link.Socket)} }

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	uid := r.Header.Get("X-Trim-Userid")
	if !uidPattern.MatchString(uid) || len(r.Header.Values("X-Trim-Userid")) != 1 {
		http.Error(w, "请从飞牛应用入口登录 FnGit Link。", 401)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, link.Base)
	if r.URL.Path == path {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method == "GET" && (path == "" || path == "/"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self' ws://127.0.0.1:*; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
		w.Write(dashboard)
	case r.Method == "GET" && path == "/link":
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		s, err := link.Connect(c, false)
		if err != nil {
			return
		}
		var published string
		defer func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.rooms[published] == s {
				delete(g.rooms, published)
			}
		}()
		timer := time.AfterFunc(12*time.Hour, func() { _ = s.Close() })
		defer timer.Stop()
		s.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "POST" && r.URL.Path == "/ready" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			key := r.Header.Get(link.ShareHeader)
			if strings.HasPrefix(r.URL.Path, link.Repo+"/") {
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
			link.Proxy(w, r, peer.Transport, "link", strings.TrimPrefix(r.URL.Path, "/use"), key)
		}))
	case path == "/meta" && r.Method == "GET":
		g.repo(w, r, uid, path)
	case strings.HasPrefix(path, link.Repo+"/"):
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Mode") != "" {
			http.Error(w, "Git clients only", 403)
			return
		}
		g.repo(w, r, uid, path)
	default:
		http.NotFound(w, r)
	}
}

// A single disposable namespace per verified NAS user. No path component supplied
// by Git is ever used to choose the repository or the account.
func (g *Gateway) repo(w http.ResponseWriter, r *http.Request, uid, path string) {
	route := strings.TrimPrefix(path, link.Repo)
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
	lock, _ := g.repos.LoadOrStore(uid, new(sync.Mutex))
	mu := lock.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	root := filepath.Join(g.root, uid)
	dir := filepath.Join(root, "probe.git")
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); os.IsNotExist(err) {
		repo, initErr := git.PlainInit(dir, true, git.WithDefaultBranch("refs/heads/main"))
		if initErr != nil {
			http.Error(w, "测试仓库初始化失败", 500)
			return
		}
		// Bound CPU when cloning several large binary blobs from a low-power NAS.
		cfg, cfgErr := repo.Config()
		if cfgErr == nil {
			cfg.Pack.Window = 0
			cfgErr = repo.SetConfig(cfg)
		}
		_ = repo.Close()
		if cfgErr != nil {
			http.Error(w, "仓库配置失败", 500)
			return
		}
	}
	if path == "/meta" {
		g.metadata(w, dir, uid)
		return
	}
	req := r.Clone(r.Context())
	req.URL.Path = "/probe.git" + route
	req.URL.RawPath = ""
	req.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	req.Header = make(http.Header)
	for _, name := range []string{"Git-Protocol", "Content-Type", "Content-Encoding"} {
		if value := r.Header.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}
	// Authentication has already completed on the local fnOS gateway socket.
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
