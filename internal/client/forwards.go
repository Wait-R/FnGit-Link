package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fngitlink/internal/link"
)

type savedForward struct {
	link.Listing
	Target  string
	Enabled bool
}
type Forward struct {
	savedForward
	URL              string
	WebURL           string `json:",omitempty"`
	ExtensionID      string `json:",omitempty"`
	Local, Online    bool
	Requests, Active int64
	Watching         bool
	Health           string
	MappedPort       int
	Bound            bool
}
type running struct {
	tcp      bool
	target   string
	ctx      context.Context
	cancel   context.CancelFunc
	requests atomic.Int64
	active   atomic.Int64
}

// Access to configs and the remote directory is serialized by c.actions.
// Inbound requests only need the current allow-list, protected by c.mu.
type forwarding struct {
	username              string
	rules                 bool
	outgoing              []link.Permission
	inactive              []link.Listing
	bindings              map[string]*binding
	storage, profile, uid string
	saved                 []savedForward
	remote                []link.Listing
	live                  map[string]*running
	warning               string
	devices               []link.Device
	prefs                 devicePrefs
	checks                map[string]*observation
	prefsError            bool
	extensions            map[string]extensionGrant
	extensionError        bool
}

func (c *Client) SetStorage(path string) {
	c.fwd.storage = path
	if path != "" {
		data, err := os.ReadFile(filepath.Join(path, "rate.json"))
		var rate int
		if err == nil && json.Unmarshal(data, &rate) == nil && link.ValidRate(rate) {
			c.pace.Set(rate)
		}
	}
}

func (c *Client) saveRate(rate int) error {
	if c.fwd.storage == "" {
		return os.ErrInvalid
	}
	return saveLocal(filepath.Join(c.fwd.storage, "rate.json"), rate)
}

var inputPort = regexp.MustCompile("(?i)^(?:http://)?(?:127[.]0[.]0[.]1:|localhost:)([0-9]{1,5})(?:/v1)?/?$|^([0-9]{1,5})$")
var dockerPorts = regexp.MustCompile(`^([0-9]{1,5})\s*:\s*([0-9]{1,5})$`)
var userID = regexp.MustCompile("^[1-9][0-9]{0,9}$")

func (c *Client) target(input string) (string, error) {
	input = strings.ReplaceAll(strings.TrimSpace(input), "：", ":")
	if c.unified {
		if pair := dockerPorts.FindStringSubmatch(input); pair != nil {
			inner, _ := strconv.Atoi(pair[2])
			if inner < 1 || inner > 65535 {
				return "", errors.New("容器端口应在 1 至 65535 之间")
			}
			input = pair[1]
		}
	}
	match := inputPort.FindStringSubmatch(input)
	if match == nil {
		return "", errors.New("请输入本机 HTTP 地址，如 127.0.0.1:1234，或只填端口")
	}
	port, _ := strconv.Atoi(match[1] + match[2])
	addr := "127.0.0.1:" + strconv.Itoa(port)
	if port < 1 || port > 65535 || addr == c.addr {
		return "", errors.New("请使用 1 至 65535 内的端口，避开助手端口")
	}
	return addr, nil
}

func (c *Client) configFile() string {
	return filepath.Join(c.fwd.storage, c.fwd.profile+"-"+c.fwd.uid+".json")
}
func (c *Client) loadConfig() error {
	if c.fwd.storage == "" {
		return nil
	}
	file, err := os.Open(c.configFile())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 65537))
	var rows []savedForward
	if err != nil || len(data) > 65536 || json.Unmarshal(data, &rows) != nil || len(rows) > link.MaxForwards {
		return os.ErrInvalid
	}
	seen := map[string]bool{}
	for _, entry := range rows {
		target, e := c.target(entry.Target)
		if e != nil || target != entry.Target || !validKey.MatchString(entry.ID) || !link.ValidLabel(entry.Name) || seen[entry.ID] || seen[target] {
			return os.ErrInvalid
		}
		seen[entry.ID] = true
		seen[target] = true
	}
	c.fwd.saved = rows
	return nil
}
func (c *Client) saveConfig(rows []savedForward) error {
	if c.fwd.storage != "" {
		if err := os.MkdirAll(c.fwd.storage, 0700); err != nil {
			return err
		}
		f, err := os.CreateTemp(c.fwd.storage, ".tmp-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(rows)
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if err = os.Rename(f.Name(), c.configFile()); err != nil {
			return err
		}
	}
	c.fwd.saved = rows
	return nil
}

func (c *Client) clearForwardsLocked() {
	for _, g := range c.fwd.extensions {
		g.cancel()
	}
	for _, b := range c.fwd.bindings {
		b.stop()
	}
	for _, v := range c.fwd.checks {
		if v.cancel != nil {
			v.cancel()
		}
	}
	for _, v := range c.fwd.live {
		v.cancel()
	}
	c.fwd = forwarding{storage: c.fwd.storage}
}

type inspectKey struct{}

func (c *Client) directory(ctx context.Context, s *link.Socket) (link.Directory, error) {
	var info link.Directory
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://link/forward-list", nil)
	if c.unified && ctx.Value(inspectKey{}) == true {
		req.Header.Set("X-FnGit-Inspect", "1")
	}
	if c.desktop && c.fwd.prefs.Alias != "" {
		req.Header.Set("X-FnGit-Device", c.fwd.prefs.Alias)
	}
	res, err := s.Transport.RoundTrip(req)
	if err != nil {
		return info, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 256<<10)).Decode(&info) != nil || !validKey.MatchString(info.Profile) || !userID.MatchString(info.UID) || len(info.Services) > 2*link.MaxForwards || len(info.Inactive) > link.MaxForwards || len(info.Outgoing) > link.MaxForwards {
		return info, os.ErrInvalid
	}
	for _, d := range info.Devices {
		if !link.ValidAlias(d.Name) || d.Name == "" || d.Services < 0 || d.Services > link.MaxForwards || d.Transport != "ws" && d.Transport != "http" {
			return info, os.ErrInvalid
		}
	}
	for _, v := range info.Services {
		if !validKey.MatchString(v.ID) || !link.ValidLabel(v.Name) || !link.ValidAlias(v.Device) {
			return info, os.ErrInvalid
		}
	}
	return info, nil
}
func (c *Client) refreshForwards(ctx context.Context, s *link.Socket) error {
	if s == nil || s.IsClosed() {
		return errors.New("请先连接飞牛")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := c.directory(ctx, s)
	if err != nil {
		c.fwd.warning = "无法读取转发列表，请检查网络和飞牛端版本（需要 0.3.0 及以上）。"
		if c.unified {
			c.fwd.warning = "无法读取端口列表，请检查飞牛连接及独立网关的配置。"
		}
		return errors.New(c.fwd.warning)
	}
	return c.applyDirectory(ctx, s, info)
}

func (c *Client) bindIdentity(info link.Directory) bool {
	if !c.unified {
		return true
	}
	if c.identityChanged || c.pinnedProfile != "" && (info.Profile != c.pinnedProfile || info.UID != c.pinnedUID) {
		c.disconnect()
		c.identityChanged = true
		c.fwd.warning = "飞牛账号或设备已变化，已停止自动连接。请核对登录账号，断开后再连接。"
		return false
	}
	c.pinnedProfile, c.pinnedUID = info.Profile, info.UID
	return true
}

func (c *Client) applyDirectory(ctx context.Context, s *link.Socket, info link.Directory) error {
	if !c.bindIdentity(info) {
		return errors.New(c.fwd.warning)
	}
	if c.fwd.profile == "" {
		c.fwd.profile = info.Profile
		c.fwd.uid = info.UID
		if err := c.loadConfig(); err != nil {
			c.fwd.profile = ""
			c.fwd.warning = "本机转发配置无法读取。为保护原设置，已暂停自动恢复。"
			return errors.New(c.fwd.warning)
		}
		if c.desktop {
			c.loadDevice()
			c.loadExtensions()
			if c.fwd.prefs.Alias != "" && len(info.Devices) > 0 {
				var err error
				info, err = c.directory(ctx, s)
				if err != nil {
					return errors.New("无法更新设备名称，请刷新")
				}
			}
		}
	}
	if !c.bindIdentity(info) {
		return errors.New(c.fwd.warning)
	}
	if c.fwd.profile != info.Profile || c.fwd.uid != info.UID {
		c.disconnect()
		return errors.New("设备或账号已变化，请重新连接")
	}
	if c.desktop && !c.unified && c.queue == nil {
		c.attachQueue(s)
	}
	c.fwd.warning = ""
	if c.fwd.prefsError {
		c.fwd.warning = "设备偏好不可读，已暂停自动监测并保留原文件。"
	}
	published := false
	for _, entry := range c.fwd.saved {
		if entry.Enabled && c.fwd.live[entry.ID] == nil {
			if err := c.publishForward(ctx, s, entry); err != nil {
				c.fwd.warning = err.Error()
			} else {
				published = true
			}
		}
	}
	// 初次读取的目录早于注册。本批全部发布完再补读一次，避免新连接要等下轮轮询才有详情。
	if c.unified && info.Rules && published {
		next, readErr := c.directory(ctx, s)
		if readErr != nil {
			if c.fwd.warning == "" {
				c.fwd.warning = "连接已发布，详情暂未更新，请刷新。"
			}
		} else if !c.bindIdentity(next) {
			return errors.New(c.fwd.warning)
		} else {
			info = next
		}
	}
	c.fwd.rules = info.Rules
	c.fwd.remote = info.Services
	c.fwd.username = info.Username
	c.fwd.outgoing = info.Outgoing
	c.fwd.inactive = info.Inactive
	c.fwd.devices = info.Devices
	if c.unified && info.Rules {
		// 同步本机名称缓存，暂停或重连时也显示上次的名称，原端口和标识保持不变。
		var updated []savedForward
		for i, entry := range c.fwd.saved {
			if c.fwd.live[entry.ID] == nil {
				continue
			}
			for _, v := range info.Services {
				if v.ID == entry.ID && !v.NAS && v.SharedBy == "" && v.Name != entry.Name {
					if updated == nil {
						updated = slices.Clone(c.fwd.saved)
					}
					updated[i].Name = v.Name
				}
			}
		}
		if updated != nil && c.saveConfig(updated) != nil {
			c.fwd.warning = "名称已在飞牛更新，本机名称缓存写入失败。"
		}
	}
	if c.unified {
		c.syncPorts(s)
	}
	return nil
}
func (c *Client) publishForward(ctx context.Context, s *link.Socket, entry savedForward) error {
	data, _ := json.Marshal(entry.Listing)
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://link/forward-register", bytes.NewReader(data))
	req.Header.Set(link.ShareHeader, entry.ID)
	res, err := s.Transport.RoundTrip(req)
	if err != nil {
		return errors.New("已保存，等待重新连接后发布。")
	}
	defer res.Body.Close()
	if res.StatusCode == 409 {
		return errors.New("相同链接已在另一台设备发布。")
	}
	if res.StatusCode != 204 {
		return errors.New("发布失败，请检查账号下在线服务数量（上限 64）。")
	}
	live, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fwd.live == nil {
		c.fwd.live = make(map[string]*running)
	}
	c.fwd.live[entry.ID] = &running{tcp: entry.TCP, target: entry.Target, ctx: live, cancel: cancel}
	return nil
}
func (c *Client) changeForward(ctx context.Context, action, id, name, target string, enabled, tcp bool) error {
	s := c.peer
	if s == nil || s.IsClosed() {
		return errors.New("请先连接飞牛")
	}
	if action == "forward-list" || c.fwd.profile == "" {
		if err := c.refreshForwards(ctx, s); err != nil || action == "forward-list" {
			return err
		}
	}
	rows := append([]savedForward{}, c.fwd.saved...)
	if action == "forward-add" {
		addr, err := c.target(target)
		if err != nil {
			return err
		}
		name = strings.TrimSpace(name)
		if name == "" {
			_, p, _ := net.SplitHostPort(addr)
			name = "HTTP · " + p
			if tcp {
				name = "TCP · " + p
			}
		}
		if !link.ValidLabel(name) {
			return errors.New("名称最多 48 个字符，不能包含控制字符")
		}
		for _, entry := range rows {
			if entry.Target == addr {
				return errors.New("该端口已添加，请从列表复制已有链接。")
			}
		}
		for _, port := range c.fwd.prefs.Bindings {
			if addr == "127.0.0.1:"+strconv.Itoa(port) {
				return errors.New("此端口已作为本机访问端口，请避免循环转发")
			}
		}
		if len(rows) >= link.MaxForwards {
			return errors.New("最多可保存 64 个服务")
		}
		rows = append(rows, savedForward{link.Listing{ID: rand.Text(), Name: name, TCP: tcp}, addr, true})
	} else {
		idx := -1
		for i, entry := range rows {
			if entry.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errors.New("只能管理本机提供的服务")
		}
		if action == "forward-delete" {
			rows = append(rows[:idx], rows[idx+1:]...)
		} else {
			rows[idx].Enabled = enabled
		}
	}
	if err := c.saveConfig(rows); err != nil {
		return errors.New("无法保存本机配置，未更改服务。")
	}
	if action == "forward-delete" || action == "forward-toggle" && !enabled {
		c.forgetCheck(id)
		if action == "forward-delete" && c.fwd.prefs.Watch[id] {
			delete(c.fwd.prefs.Watch, id)
			if saveLocal(c.deviceFile(), c.fwd.prefs) != nil {
				c.fwd.prefsError = true
				for key := range c.fwd.checks {
					c.forgetCheck(key)
				}
			}
		}
		c.mu.Lock()
		if run := c.fwd.live[id]; run != nil {
			run.cancel()
			delete(c.fwd.live, id)
		}
		c.mu.Unlock()
		for i, entry := range c.fwd.remote {
			if entry.ID == id {
				c.fwd.remote = append(c.fwd.remote[:i], c.fwd.remote[i+1:]...)
				break
			}
		}
		route := "/forward-stop"
		if action == "forward-delete" && c.unified {
			route = "/forward-delete"
		}
		if s.Call(ctx, route, id) != nil {
			c.fwd.warning = "本机已停止转发，飞牛列表稍后更新。"
			if route == "/forward-delete" {
				c.fwd.warning = "本机已停止并移除连接，尚未确认飞牛端的分享清理结果，请在「我分享的」里核对。"
			}
			return nil
		}
	}
	if err := c.refreshForwards(ctx, s); err != nil {
		c.fwd.warning = fmt.Sprintf("已保存。%s", err)
	}
	return nil
}
func (c *Client) forwardStatus(st *Status) {
	st.Warning = c.fwd.warning
	if c.unified {
		st.Profile, st.IdentityChanged = c.pinnedProfile, c.identityChanged
		st.ExtensionCount, st.ExtensionError = len(c.fwd.extensions), c.fwd.extensionError
		if st.ExtensionError {
			st.Warning += " 本机扩展授权配置不可用，已禁用扩展访问。"
		}
	}
	st.Rules = st.Online && c.fwd.rules
	details := make(map[string]link.Listing)
	if st.Rules {
		for _, v := range c.fwd.remote {
			if v.SharedBy == "" && !v.NAS {
				details[v.ID] = v
			}
		}
	}
	// 列表快照取得后才会恢复发布。用当前成功注册的服务数修正本机这一行。
	if st.Online {
		st.Devices = slices.Clone(c.fwd.devices)
		for i, d := range st.Devices {
			if d.Local {
				st.Devices[i].Services = len(c.fwd.live)
			}
		}
	}
	st.DeviceName = c.fwd.prefs.Alias
	st.Username = c.fwd.username
	st.AccountID = c.fwd.uid
	st.Outgoing = c.fwd.outgoing
	if st.Rules {
		st.Inactive = c.fwd.inactive
	}
	st.Forwards = []Forward{}
	st.Ready = c.fwd.profile != "" && st.Online
	seen := map[string]bool{}
	base := "http://" + c.addr + "/f/"
	for _, entry := range c.fwd.saved {
		row := Forward{savedForward: entry, Local: true, URL: base + entry.ID}
		if live := c.fwd.live[entry.ID]; live != nil && st.Online {
			row.Online = true
			if v, ok := details[entry.ID]; ok {
				row.Info = v.Info
				row.Name = v.Name
			}
			row.Requests = live.requests.Load()
			row.Active = live.active.Load()
		}
		seen[entry.ID] = true
		st.Forwards = append(st.Forwards, row)
	}
	for _, entry := range c.fwd.remote {
		if !seen[entry.ID] {
			seen[entry.ID] = true
			st.Forwards = append(st.Forwards, Forward{savedForward: savedForward{Listing: entry, Enabled: true}, Online: st.Online, URL: base + entry.ID})
		}
	}
	if c.unified {
		for id := range c.fwd.prefs.Bindings {
			if !seen[id] {
				st.Forwards = append(st.Forwards, Forward{savedForward: savedForward{Listing: link.Listing{ID: id, Name: "离线映射", TCP: true}}})
			}
		}
	}
	for i := range st.Forwards {
		row := &st.Forwards[i]
		if c.unified && row.TCP {
			row.MappedPort = c.fwd.prefs.Bindings[row.ID]
			row.Bound = c.fwd.bindings[row.ID] != nil
			row.URL = ""
			continue
		}
		if c.unified {
			row.WebURL = "http://" + c.siteHost(row.ID) + "/"
			row.ExtensionID = c.fwd.extensions[row.ID].id
		}
		row.Watching = !c.unified && !c.fwd.prefsError && c.fwd.prefs.Watch[row.ID]
		if result := c.fwd.checks[row.ID]; row.Online && row.Watching && result != nil {
			row.Health = result.report
		}
	}
}

// 部分原生客户端自动跟随重定向时附带 Referer。只接受同一回环链接，
// 拒绝带浏览器来源或导航标记的请求。代理不会把 Referer 传给提供端。
func fixedLinkRequest(r *http.Request, id string) bool {
	refs := r.Header.Values("Referer")
	if refs == nil {
		return localAPIRequest(r)
	}
	if len(refs) != 1 || r.Header.Values("Sec-Fetch-Mode") != nil {
		return false
	}
	ref, err := url.Parse(refs[0])
	if err != nil || ref.Scheme != "http" || ref.Host != r.Host || ref.User != nil {
		return false
	}
	prefix := "/f/" + id
	if ref.Path != prefix && !strings.HasPrefix(ref.Path, prefix+"/") {
		return false
	}
	check := r.Clone(r.Context())
	check.Header.Del("Referer")
	return localAPIRequest(check)
}

func (c *Client) consumeForward(w http.ResponseWriter, r *http.Request) {
	id, _ := link.ForwardPath(r.URL.Path)
	if c.openWebsite(w, r, id) {
		return
	}
	if !validKey.MatchString(id) || !fixedLinkRequest(r, id) {
		http.Error(w, "local API clients only", 403)
		return
	}
	c.mu.RLock()
	s := c.peer
	c.mu.RUnlock()
	if s == nil || s.IsClosed() {
		http.Error(w, "飞牛连接已断开，请在网关中重新连接", 503)
		return
	}
	if r.ContentLength != 0 && r.ProtoMajor == 1 {
		if http.NewResponseController(w).EnableFullDuplex() != nil {
			http.Error(w, "streaming unavailable", 500)
			return
		}
	}
	leave := c.enterActive()
	if leave == nil {
		http.Error(w, "网关正在更新", http.StatusServiceUnavailable)
		return
	}
	defer leave()
	link.Proxy(c.pace.Forward(w, r), r, s.Transport, "link", r.URL.Path, "")
}
func (c *Client) provideForward(w http.ResponseWriter, r *http.Request) {
	id, _ := link.ForwardPath(r.URL.Path)
	c.mu.RLock()
	run := c.fwd.live[id]
	c.mu.RUnlock()
	tcp := c.unified && strings.HasPrefix(r.URL.Path, "/tcp/")
	if run == nil || run.tcp != tcp || id != r.Header.Get(link.ShareHeader) || run.ctx.Err() != nil {
		http.Error(w, "service offline", 503)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	detach := context.AfterFunc(run.ctx, cancel)
	defer detach()
	run.requests.Add(1)
	run.active.Add(1)
	defer run.active.Add(-1)
	leave := c.enterActive()
	if leave == nil {
		http.Error(w, "网关正在更新", http.StatusServiceUnavailable)
		return
	}
	defer leave()
	if tcp {
		link.AcceptTCP(w, r.WithContext(ctx), nil, "", run.target)
		return
	}
	if c.unified && strings.HasPrefix(r.URL.Path, "/web/") {
		link.ProxyWebsite(w, r.WithContext(ctx), run.target)
		return
	}
	link.ProxyService(w, r.WithContext(ctx), run.target)
}

// 仅经配对通道提交。旧飞牛端不能将限时分享静默降级成永久分享。
func (c *Client) sharePort(ctx context.Context, in link.RuleAction, generation uint64) error {
	if !c.fwd.rules && (in.Action == "settings" || in.TTL != 0) {
		return errors.New("请先升级飞牛端至 0.3.0")
	}
	st := c.status()
	if !c.unified || !st.Online || st.Generation != generation || !validKey.MatchString(in.ID) {
		return errors.New("当前连接已变化，请刷新")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	data, _ := json.Marshal(in)
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://link/forward-share", bytes.NewReader(data))
	res, err := c.peer.Transport.RoundTrip(req)
	if err != nil {
		return errors.New("提交失败，请刷新核对规则状态")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var msg struct{ Error string }
		if json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&msg) == nil && msg.Error != "" {
			return errors.New(msg.Error)
		}
		return errors.New("操作失败，请检查飞牛网关版本")
	}
	return c.refreshForwards(ctx, c.peer)
}
