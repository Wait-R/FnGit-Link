package gateway

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"time"

	"fngitlink/internal/link"
)

type ruleOption struct {
	Name   string
	Limit  int
	Pinned bool
}

func (o ruleOption) valid() bool {
	return link.ValidRate(o.Limit) && (o.Name == "" || link.ValidLabel(o.Name))
}

// 调用方持有 g.mu。置顶归查看者，名字和限速归提供者，分享标识始终不变。
func (g *Gateway) editRule(uid string, in shareInput) (int, string) {
	key := uid + "/" + in.ID
	p := g.access
	_, _, guest := g.sharedRoute(uid, in.ID)
	if guest {
		if in.Pin == nil || in.Name != "" || in.Limit != nil {
			return 403, "接收人只能为自己置顶"
		}
	} else if row := g.forwards[key]; g.localByID(uid, in.ID) == nil && (row.owner == nil || row.owner.IsClosed()) {
		return 403, "只能设置自己创建的连接，电脑端口需在线"
	}
	if in.Limit == nil && in.Pin == nil && in.Name == "" {
		return 400, "请指定要修改的设置"
	}
	rule := p.Rules[key]
	if in.Name != "" {
		rule.Name = strings.TrimSpace(in.Name)
		if !link.ValidLabel(rule.Name) {
			return 400, "名称应为 1 至 48 个字符，不能包含控制字符"
		}
	}
	if in.Limit != nil {
		rule.Limit = *in.Limit
	}
	if !rule.valid() {
		return 400, "限速请填 0 或 16 至 1048576 之间的整数"
	}
	if in.Pin != nil {
		rule.Pinned = *in.Pin
	}
	state := p.accessFile
	state.Rules = maps.Clone(p.Rules)
	if state.Rules == nil {
		state.Rules = map[string]ruleOption{}
	}
	if rule == (ruleOption{}) {
		delete(state.Rules, key)
	} else {
		state.Rules[key] = rule
	}
	if in.Name != "" {
		state.Grants = maps.Clone(p.Grants)
		for id, v := range p.Grants {
			if v.From == uid && v.Source == in.ID {
				v.Name = rule.Name
				state.Grants[id] = v
			}
		}
	}
	if saveJSON(g.root, accessName, state) != nil {
		return 500, "设置保存失败，原规则未变"
	}
	p.accessFile = state
	if !guest {
		g.meter(uid, in.ID).traffic.Limit(rule.Limit)
	}
	return 0, ""
}

type ruleMeter struct {
	traffic  link.Traffic
	reach    string
	checked  time.Time
	checking bool
	local    *localPort
	peer     *link.Socket
}

// 仅读写目录和启动检查时持有网关锁，不持锁连接目标或等待限速。
func (g *Gateway) meter(uid, id string) *ruleMeter {
	key := uid + "/" + id
	m := g.meters[key]
	if m == nil {
		m = &ruleMeter{}
		m.traffic.Limit(g.access.Rules[key].Limit)
		g.meters[key] = m
	}
	return m
}
func (m *ruleMeter) info() *link.RuleInfo {
	v := &link.RuleInfo{}
	if !m.checked.IsZero() && time.Since(m.checked) < 90*time.Second {
		v.Reach = m.reach
		v.Checked = m.checked.Unix()
	} else if m.checking {
		v.Reach = "checking"
	}
	return v
}
func (g *Gateway) ownerInfo(uid, id string, name *string, enabled bool) *link.RuleInfo {
	o := g.access.Rules[uid+"/"+id]
	if o.Name != "" {
		*name = o.Name
	}
	m := g.meter(uid, id)
	v := m.info()
	v.Pinned = o.Pinned
	v.Limit = o.Limit
	v.Usage = m.traffic.Snapshot()
	if !enabled {
		v.Reach = "paused"
	}
	return v
}
func (g *Gateway) recipientInfo(uid, id string, grant grantRecord) *link.RuleInfo {
	v := g.meter(grant.From, grant.Source).info()
	v.Pinned = g.access.Rules[uid+"/"+id].Pinned
	v.Expires = grant.Expires
	return v
}
func (g *Gateway) checkVisible(uid string) {
	for _, p := range g.ports[uid] {
		if p.Enabled {
			g.scheduleCheck(uid, p.ID, p, nil)
		}
	}
	for key, row := range g.forwards {
		if strings.HasPrefix(key, uid+"/") && !row.owner.IsClosed() {
			g.scheduleCheck(uid, row.service.ID, nil, row.owner)
		}
	}
	for id, v := range g.access.Grants {
		if _, _, ok := g.sharedRoute(uid, id); !ok {
			continue
		}
		if v.NAS {
			if p := g.localByID(v.From, v.Source); p != nil && p.Enabled {
				g.scheduleCheck(v.From, v.Source, p, nil)
			}
		} else if row := g.forwards[v.From+"/"+v.Source]; row.owner != nil && !row.owner.IsClosed() {
			g.scheduleCheck(v.From, v.Source, nil, row.owner)
		}
	}
}
func (g *Gateway) scheduleCheck(uid, id string, p *localPort, s *link.Socket) {
	m := g.meter(uid, id)
	if m.peer != s || m.local != p {
		m.checked = time.Time{}
		m.peer = s
		m.local = p
	}
	if m.checking || time.Since(m.checked) < 30*time.Second {
		return
	}
	m.checking = true
	go func() {
		// 限制正在连接的检查数。让排在后面的规则也能轮到，避免只检查列表前六条。
		select {
		case g.checks <- struct{}{}:
		case <-time.After(25 * time.Second):
			g.mu.Lock()
			m.checking = false
			g.mu.Unlock()
			return
		}
		defer func() { <-g.checks }()
		g.mu.Lock()
		stale := m.peer != s || m.local != p || g.localByID(uid, id) != p || g.forwards[uid+"/"+id].owner != s
		if stale {
			m.checking = false
		}
		g.mu.Unlock()
		if stale {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		result := "unknown"
		if p != nil {
			defer context.AfterFunc(p.ctx, cancel)()
			result = link.Reachable(ctx, p.address(), p.TCP)
		} else {
			req, _ := http.NewRequestWithContext(ctx, "POST", "http://link/check", nil)
			req.Header.Set(link.ShareHeader, id)
			if res, e := s.Transport.RoundTrip(req); e == nil {
				res.Body.Close()
				if value := res.Header.Get("X-FnGit-Reach"); res.StatusCode == 204 && (value == "tcp" || value == "down" || strings.HasPrefix(value, "HTTP ") && len(value) == 8) {
					result = value
				}
			}
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		m.checking = false
		if m.peer != s || m.local != p || g.localByID(uid, id) != p || g.forwards[uid+"/"+id].owner != s {
			return
		}
		m.reach = result
		m.checked = time.Now()
	}()
}
