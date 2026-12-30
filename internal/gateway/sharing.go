package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fngitlink/internal/link"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// 所有者和分享都只认网关鉴权后的 UID。名字只用于初次核对、显示和查找。
type person struct {
	Name  string
	Admin bool
}
type accessFile struct {
	Owner  string
	People map[string]person
	Grants map[string]grantRecord
	Rules  map[string]ruleOption `json:",omitempty"`
}
type grantRecord struct {
	From, To, Source, Name string
	NAS, TCP               bool
	Expires                int64 `json:",omitempty"`
}
type activeGrant struct {
	ctx  context.Context
	stop context.CancelFunc
}
type permissions struct {
	accessFile
	installer string
	active    map[string]activeGrant
	failed    bool
}

const accessName = "gateway-access.json"

func validAccount(value string) bool {
	return value != "" && len(value) <= 256 && utf8.ValidString(value) && strings.TrimSpace(value) == value && strings.IndexFunc(value, func(c rune) bool { return unicode.IsControl(c) || unicode.In(c, unicode.Cf) }) < 0
}
func (v grantRecord) expired() bool { return v.Expires != 0 && time.Now().Unix() >= v.Expires }
func newGrant(v grantRecord) activeGrant {
	if v.Expires != 0 {
		ctx, cancel := context.WithDeadline(context.Background(), time.Unix(v.Expires, 0))
		return activeGrant{ctx, cancel}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return activeGrant{ctx, cancel}
}
func readPermissions(root, installer string) *permissions {
	p := &permissions{installer: strings.TrimSpace(installer), active: map[string]activeGrant{}}
	p.People = map[string]person{}
	p.Grants = map[string]grantRecord{}
	if readJSON(root, accessName, &p.accessFile) != nil || p.People == nil || p.Grants == nil || !validAccount(p.installer) || (p.Owner != "" && (!uidPattern.MatchString(p.Owner) || p.People[p.Owner].Name == "")) {
		p.failed = true
		return p
	}
	for uid, u := range p.People {
		if !uidPattern.MatchString(uid) || !validAccount(u.Name) {
			p.failed = true
			return p
		}
	}
	for key, rule := range p.Rules {
		uid, id, _ := strings.Cut(key, "/")
		if !uidPattern.MatchString(uid) || !keyPattern.MatchString(id) || !rule.valid() {
			p.failed = true
			return p
		}
	}
	for id, v := range p.Grants {
		if v.Expires < 0 || !keyPattern.MatchString(id) || !keyPattern.MatchString(v.Source) || p.People[v.To].Name == "" || p.People[v.From].Name == "" || v.To == v.From || !link.ValidLabel(v.Name) {
			p.failed = true
			return p
		}
		if v.expired() {
			delete(p.Grants, id)
			delete(p.Rules, v.To+"/"+id)
			continue
		}
		p.active[id] = newGrant(v)
	}
	return p
}

func (g *Gateway) identity(r *http.Request, uid string) bool {
	name := r.Header.Get("X-Trim-Username")
	if len(r.Header.Values("X-Trim-Username")) > 1 {
		return false
	}
	if name == "" {
		name = "#" + uid
	}
	if !validAccount(name) {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.access
	if p.failed {
		return false
	}
	current := person{name, isAdmin(r)}
	if p.People[uid] == current {
		return true
	}
	state := p.accessFile
	state.People = maps.Clone(p.People)
	state.People[uid] = current
	if state.Owner == "" && current.Admin && (p.installer == "#"+uid || !strings.HasPrefix(p.installer, "#") && p.installer == name) {
		state.Owner = uid
	}
	if os.MkdirAll(g.root, 0700) != nil || saveJSON(g.root, accessName, state) != nil {
		return false
	}
	p.accessFile = state
	return true
}
func (g *Gateway) manages(uid string, admin bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return admin && g.access.Owner == uid && g.access.People[uid].Admin
}

type shareInput = link.RuleAction
type accessView struct {
	Username, UID string
	Outgoing      []link.Permission
	Received      []link.Listing
	Inactive      []link.Listing `json:",omitempty"`
}

func (p *permissions) find(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "#") {
		uid := strings.TrimPrefix(value, "#")
		if _, ok := p.People[uid]; ok {
			return uid
		}
		return ""
	}
	found := ""
	for uid, who := range p.People {
		if who.Name == value {
			if found != "" {
				return ""
			}
			found = uid
		}
	}
	return found
}

// 写盘成功后再切换目录，撤销同步取消已经建立的 HTTP、事件流与网页连接。
// 调用方持有 g.mu。
func (g *Gateway) storeGrants(next map[string]grantRecord, removed ...string) bool {
	p := g.access
	state := p.accessFile
	state.Grants = next
	state.Rules = maps.Clone(p.Rules)
	for _, k := range removed {
		delete(state.Rules, k)
	}
	for id, v := range p.Grants {
		if _, keep := next[id]; !keep {
			delete(state.Rules, v.To+"/"+id)
		}
	}
	if saveJSON(g.root, accessName, state) != nil {
		return false
	}
	for id, v := range p.active {
		if _, ok := next[id]; !ok {
			v.stop()
			delete(p.active, id)
		}
	}
	for id := range next {
		if _, ok := p.active[id]; !ok {
			p.active[id] = newGrant(next[id])
		}
	}
	p.accessFile = state
	return true
}
func (g *Gateway) forgetGrants(uid, id string, nas bool) bool {
	var next map[string]grantRecord
	for key, v := range g.access.Grants {
		if v.From == uid && v.Source == id && v.NAS == nas {
			if next == nil {
				next = maps.Clone(g.access.Grants)
			}
			delete(next, key)
		}
	}
	k := uid + "/" + id
	if next == nil && g.access.Rules[k] == (ruleOption{}) {
		return true
	}
	if next == nil {
		next = maps.Clone(g.access.Grants)
	}
	return g.storeGrants(next, k)
}
func (g *Gateway) shareAPI(w http.ResponseWriter, r *http.Request, uid string, desktop bool) {
	if r.Method != "POST" {
		problem(w, 405, "请提交分享操作")
		return
	}
	if !desktop {
		if _, ok := pageOrigin(r); !ok || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			problem(w, 403, "请在应用中操作")
			return
		}
	}
	var in shareInput
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF || !keyPattern.MatchString(in.ID) {
		problem(w, 400, "分享格式无效")
		return
	}
	if g.loadPorts(uid) != nil {
		problem(w, 500, "无法读取当前配置")
		return
	}
	code, msg := g.changeShare(uid, in)
	if code != 0 {
		problem(w, code, msg)
		return
	}
	jsonReply(w, map[string]bool{"ok": true})
}

func (g *Gateway) changeShare(uid string, in shareInput) (int, string) {
	defer g.locks.take("ports/"+uid, true, false)()
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.access
	if in.Action == "settings" {
		return g.editRule(uid, in)
	}
	next := maps.Clone(p.Grants)
	for id, v := range next {
		if v.expired() {
			delete(next, id)
		}
	}
	switch in.Action {
	case "share":
		v := grantRecord{From: uid, Source: in.ID}
		if port := g.localByID(uid, in.ID); port != nil {
			v.NAS = true
			v.Name = port.Name
			v.TCP = port.TCP
		} else if x := g.forwards[uid+"/"+in.ID]; x.owner != nil && !x.owner.IsClosed() {
			v.Name = x.service.Name
			v.TCP = x.service.TCP
		} else {
			return 403, "只能分享自己创建的连接，电脑端口需在线"
		}
		if in.TTL < 0 || in.TTL > 365*86400 {
			return 400, "分享时长须在一年内"
		}
		if in.TTL > 0 {
			v.Expires = time.Now().Unix() + in.TTL
		}
		if alias := p.Rules[uid+"/"+in.ID].Name; alias != "" {
			v.Name = alias
		}
		v.To = p.find(in.Recipient)
		if v.To == "" {
			return 400, "未找到该用户，请对方先打开一次网关，再核对账号名或 #UID"
		}
		if v.To == uid {
			return 400, "同一账号已可直接访问"
		}
		sent, received := 0, 0
		for _, old := range next {
			if old.From == uid {
				sent++
			}
			if old.To == v.To {
				received++
			}
			if old.From == v.From && old.To == v.To && old.Source == v.Source {
				return 409, "已分享给此账号"
			}
		}
		if sent >= link.MaxForwards || received >= link.MaxForwards {
			return 409, "分享数量已达上限"
		}
		next[rand.Text()] = v
	case "revoke":
		v, ok := next[in.ID]
		if !ok || v.From != uid {
			return 403, "只有连接所有者可以取消分享"
		}
		delete(next, in.ID)
	default:
		return 400, "未知分享操作"
	}
	if !g.storeGrants(next) {
		return 500, "保存失败，原分享保持不变"
	}
	return 0, ""
}

// 由受邀者的专属标识查找所有者的服务。受邀者不能指定所有者或真实目标。
func (g *Gateway) sharedRoute(uid, id string) (grantRecord, context.Context, bool) {
	p := g.access
	v, ok := p.Grants[id]
	if !ok || v.To != uid || v.expired() {
		return grantRecord{}, nil, false
	}
	run := p.active[id]
	if run.ctx == nil || run.ctx.Err() != nil {
		return grantRecord{}, nil, false
	}
	return v, run.ctx, true
}
func (g *Gateway) sharedView(uid string) accessView {
	p := g.access
	view := accessView{Username: p.People[uid].Name, UID: uid, Outgoing: []link.Permission{}, Received: []link.Listing{}}
	for id, v := range p.Grants {
		if v.expired() {
			continue
		}
		if v.From == uid {
			view.Outgoing = append(view.Outgoing, link.Permission{ID: id, Source: v.Source, Name: v.Name, Recipient: p.People[v.To].Name, User: v.To, Expires: v.Expires})
		}
		if _, _, ok := g.sharedRoute(uid, id); !ok {
			continue
		}
		item := link.Listing{ID: id, Name: v.Name, NAS: v.NAS, TCP: v.TCP, SharedBy: p.People[v.From].Name, Info: g.recipientInfo(uid, id, v)}
		unavailable := ""
		if v.NAS {
			port := g.localByID(v.From, v.Source)
			if port == nil || port.TCP != v.TCP {
				continue
			}
			if !port.Enabled {
				unavailable = "paused"
			}
		} else if x := g.forwards[v.From+"/"+v.Source]; x.owner == nil || x.owner.IsClosed() || x.service.TCP != v.TCP {
			unavailable = "offline"
		}
		// 只给仍获授权的接收者显示占位状态，不进入可访问目录或自动恢复映射。
		if unavailable != "" {
			item.Info.Reach = unavailable
			item.Info.Checked = 0
			view.Inactive = append(view.Inactive, item)
			continue
		}
		view.Received = append(view.Received, item)
	}
	slices.SortFunc(view.Outgoing, func(a, b link.Permission) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(view.Inactive, func(a, b link.Listing) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(view.Received, func(a, b link.Listing) int { return strings.Compare(a.ID, b.ID) })
	return view
}

func (g *Gateway) prepareShares(uid string) error {
	if err := g.loadPorts(uid); err != nil {
		return err
	}
	g.mu.Lock()
	owners := map[string]bool{}
	for _, v := range g.access.Grants {
		if v.NAS && v.To == uid && !v.expired() {
			owners[v.From] = true
		}
	}
	g.mu.Unlock()
	for owner := range owners {
		_ = g.loadPorts(owner)
	}
	return nil
}

// 共享 API 的同服务跳转仍然指向接收者自己的地址。
type aliasWriter struct {
	http.ResponseWriter
	source, alias string
}

func (w *aliasWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *aliasWriter) WriteHeader(code int) {
	if code >= 300 && code < 400 {
		if loc := w.Header().Get("Location"); strings.HasPrefix(loc, "/f/"+w.source) {
			w.Header().Set("Location", "/f/"+w.alias+strings.TrimPrefix(loc, "/f/"+w.source))
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (p *localPort) serveTCP(w http.ResponseWriter, r *http.Request) {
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
	link.AcceptTCP(w, r.WithContext(ctx), nil, "", p.address())
}
