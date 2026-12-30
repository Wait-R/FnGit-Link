package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fngitlink/internal/link"
	rel "fngitlink/internal/release"
)

// 独立应用不启动 Git、GitHub 同步、仓库迁移或旧配对码服务。
func NewUnified(root, installer string) *Gateway {
	return newUnifiedWith(root, installer, nil, nil)
}

// newUnifiedWith 允许包内测试注入发布源和可信公钥，生产入口始终使用内置配置。
func newUnifiedWith(root, installer string, source *rel.Source, verifier *rel.Verifier) *Gateway {
	g := NewEmbedded(root)
	g.access = readPermissions(root, installer)
	g.meters = make(map[string]*ruleMeter)
	g.checks = make(chan struct{}, 6)
	g.ports = make(map[string][]*localPort)
	g.loadUsage()
	g.desktop = newDesktopManager(g, source, verifier)
	return g
}

func isAdmin(r *http.Request) bool {
	return len(r.Header.Values("X-Trim-Isadmin")) == 1 && r.Header.Get("X-Trim-Isadmin") == "true"
}

type portRule struct {
	ID, Name string
	Port     int
	Enabled  bool
	TCP      bool
}

type localPort struct {
	portRule
	ctx              context.Context
	cancel           context.CancelFunc
	requests, active atomic.Int64
}

func livePort(rule portRule) *localPort {
	ctx, cancel := context.WithCancel(context.Background())
	return &localPort{portRule: rule, ctx: ctx, cancel: cancel}
}

func (p *localPort) address() string { return "127.0.0.1:" + strconv.Itoa(p.Port) }

func allowedPort(n int) bool {
	// 不将飞牛管理入口或统一网关本身当作下游服务。
	return n > 0 && n <= 65535 && n != 5666 && n != 5667 && n != link.GatewayPort
}

const portFile = "ports.json"

// 第一个已认证请求按账号恢复配置。配置损坏时拒绝覆盖原文件。
func (g *Gateway) loadPorts(uid string) error {
	g.mu.Lock()
	_, loaded := g.ports[uid]
	g.mu.Unlock()
	if loaded {
		return nil
	}
	defer g.locks.take("ports/"+uid, true, false)()
	g.mu.Lock()
	_, loaded = g.ports[uid]
	g.mu.Unlock()
	if loaded {
		return nil
	}
	var rows []portRule
	if err := readJSON(filepath.Join(g.root, uid), portFile, &rows); err != nil {
		return err
	}
	if len(rows) > link.MaxForwards {
		return os.ErrInvalid
	}
	ids, ports := map[string]bool{}, map[int]bool{}
	for _, row := range rows {
		if !keyPattern.MatchString(row.ID) || !link.ValidLabel(row.Name) || !allowedPort(row.Port) || ids[row.ID] || ports[row.Port] {
			return os.ErrInvalid
		}
		ids[row.ID], ports[row.Port] = true, true
	}
	list := make([]*localPort, 0, len(rows))
	for _, row := range rows {
		list = append(list, livePort(row))
	}
	g.mu.Lock()
	g.ports[uid] = list
	g.mu.Unlock()
	return nil
}

// 只在持有 g.mu 时调用。暂停的链接仍保留标识，不得被电脑端抢占。
func (g *Gateway) localByID(uid, id string) *localPort {
	for _, p := range g.ports[uid] {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (g *Gateway) onlineCount(uid string) int {
	count := 0
	for _, p := range g.ports[uid] {
		if p.Enabled {
			count++
		}
	}
	for key, row := range g.forwards {
		if strings.HasPrefix(key, uid+"/") && !row.owner.IsClosed() {
			count++
		}
	}
	return count
}

type portInput struct {
	Action, ID, Name string
	Port             int
	Enabled          *bool
	TCP              bool
}
type portView struct {
	portRule
	Info             *link.RuleInfo
	Requests, Active int64
}
type portDashboard struct {
	accessView
	Admin      bool
	Ports      []portView
	Computers  []link.Listing
	Devices    int
	Version    string
	ClientPort int
	Rate       int
}

func (g *Gateway) portsAPI(w http.ResponseWriter, r *http.Request, uid string) {
	admin := g.manages(uid, isAdmin(r))
	if r.Method != "GET" && r.Method != "POST" {
		problem(w, 405, "仅支持读取和配置")
		return
	}
	var in portInput
	if r.Method == "POST" {
		if _, ok := pageOrigin(r); !ok || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			problem(w, 403, "请在飞牛应用内操作")
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF {
			problem(w, 400, "配置格式错误")
			return
		}
	}
	if g.prepareShares(uid) != nil {
		problem(w, 500, "端口配置不可读，已保留原文件")
		return
	}
	if r.Method == "POST" {
		if in.Action == "probe" {
			g.mu.Lock()
			p := g.localByID(uid, in.ID)
			g.mu.Unlock()
			if p == nil || !p.Enabled || p.TCP {
				problem(w, 409, "此链接未发布")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			defer context.AfterFunc(p.ctx, cancel)()
			req, _ := http.NewRequestWithContext(ctx, "HEAD", "http://"+p.address()+"/", nil)
			start := time.Now()
			res, err := link.LocalTransport.RoundTrip(req)
			if err != nil {
				problem(w, 502, "未收到 HTTP 响应，请检查端口与本机服务")
				return
			}
			res.Body.Close()
			jsonReply(w, map[string]any{"Status": res.StatusCode, "Millis": time.Since(start).Milliseconds()})
			return
		}
		if code, msg := g.updatePort(uid, in); code != 0 {
			problem(w, code, msg)
			return
		}
	}
	view := portDashboard{Admin: admin, Ports: []portView{}, Computers: []link.Listing{}, Version: g.releaseVersion(), ClientPort: link.GatewayPort}
	g.mu.Lock()
	if r.URL.Query().Get("inspect") == "1" {
		g.checkVisible(uid)
	}
	view.accessView = g.sharedView(uid)
	if admin {
		view.Rate = g.pace.Rate()
	}
	for _, p := range g.ports[uid] {
		v := portView{p.portRule, nil, p.requests.Load(), p.active.Load()}
		v.Info = g.ownerInfo(uid, p.ID, &v.Name, p.Enabled)
		view.Ports = append(view.Ports, v)
	}
	for s, d := range g.devices {
		if d.uid == uid && !s.IsClosed() {
			view.Devices++
		}
	}
	for k, row := range g.forwards {
		if strings.HasPrefix(k, uid+"/") && !row.owner.IsClosed() {
			v := row.service
			v.Device = g.devices[row.owner].name()
			v.Info = g.ownerInfo(uid, v.ID, &v.Name, true)
			view.Computers = append(view.Computers, v)
		}
	}
	g.mu.Unlock()
	jsonReply(w, view)
}

func (g *Gateway) updatePort(uid string, in portInput) (int, string) {
	defer g.locks.take("ports/"+uid, true, false)()
	g.mu.Lock()
	current := g.ports[uid]
	old := g.localByID(uid, in.ID)
	count := g.onlineCount(uid)
	g.mu.Unlock()
	rules := make([]portRule, 0, len(current)+1)
	if in.Action == "add" {
		if !allowedPort(in.Port) {
			return 400, "请输入 1 至 65535 的端口，避开飞牛管理和网关端口"
		}
		if len(current) >= link.MaxForwards || count >= link.MaxForwards {
			return 409, "服务数量已达上限"
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" {
			in.Name = fmt.Sprintf("网页 · %d", in.Port)
			if in.TCP {
				in.Name = fmt.Sprintf("TCP · %d", in.Port)
			}
		}
		if !link.ValidLabel(in.Name) {
			return 400, "服务名最多 48 个字符，不能包含控制字符"
		}
		for _, p := range current {
			if p.Port == in.Port {
				return 409, "端口已经添加，请使用已有链接"
			}
			rules = append(rules, p.portRule)
		}
		rules = append(rules, portRule{rand.Text(), in.Name, in.Port, true, in.TCP})
	} else {
		if in.Action != "remove" && (in.Action != "toggle" || in.Enabled == nil) {
			return 400, "端口操作无效"
		}
		if old == nil {
			return 404, "找不到此链接，请刷新列表"
		}
		for _, p := range current {
			v := p.portRule
			if p == old {
				if in.Action == "remove" {
					continue
				}
				if !p.Enabled && *in.Enabled && count >= link.MaxForwards {
					return 409, "服务数量已达上限"
				}
				v.Enabled = *in.Enabled
			}
			rules = append(rules, v)
		}
	}
	dir := filepath.Join(g.root, uid)
	if os.MkdirAll(dir, 0700) != nil || saveJSON(dir, portFile, rules) != nil {
		return 500, "保存失败，现有转发未改变"
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	next := make([]*localPort, 0, len(rules))
	for _, v := range rules {
		p := g.localByID(uid, v.ID)
		if p == nil || p.Enabled != v.Enabled {
			p = livePort(v)
		}
		next = append(next, p)
	}
	g.ports[uid] = next
	if old != nil && g.localByID(uid, old.ID) != old {
		old.cancel()
		if m := g.meters[uid+"/"+old.ID]; m != nil {
			m.local = nil
			m.checked = time.Time{}
		}
	}
	if in.Action == "remove" && old != nil {
		delete(g.meters, uid+"/"+old.ID)
	}
	if in.Action == "remove" && old != nil && !g.forgetGrants(uid, old.ID, true) {
		return 500, "端口已移除并停止服务，但分享记录清理失败，请刷新并手动撤销。"
	}
	return 0, ""
}

func (p *localPort) serve(w http.ResponseWriter, r *http.Request, web bool) {
	if !p.Enabled || p.ctx.Err() != nil {
		http.Error(w, "此端口已暂停", 503)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(p.ctx, cancel)()
	p.requests.Add(1)
	p.active.Add(1)
	defer p.active.Add(-1)
	if web {
		link.ProxyWebsite(w, r.WithContext(ctx), p.address())
		return
	}
	link.ProxyService(w, r.WithContext(ctx), p.address())
}
