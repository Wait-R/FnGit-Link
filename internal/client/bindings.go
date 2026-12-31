package client

import (
	"context"
	"errors"
	"fngitlink/internal/link"
	"maps"
	"net"
	"strconv"
	"time"
)

// 只监听当前电脑回环地址。每次接受连接均由飞牛端按账号、服务类型和分享状态重新授权。
type binding struct {
	ctx      context.Context
	listener *net.TCPListener
	cancel   context.CancelFunc
}

func (b *binding) stop() { b.cancel(); b.listener.Close() }
func (c *Client) reservePort(port int) (*binding, error) {
	address := "127.0.0.1:" + strconv.Itoa(port)
	if port < 1 || port > 65535 || address == c.addr {
		return nil, errors.New("请填写 1 至 65535 内可用的本机端口，避开网关端口")
	}
	for _, row := range c.fwd.saved {
		if row.Target == address {
			return nil, errors.New("这个端口已经用于发布服务，请换一个端口")
		}
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		return nil, errors.New("本机端口已被占用或不可监听，请换一个端口")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &binding{ctx: ctx, listener: ln, cancel: cancel}, nil
}

// 先占用端口，再保存设置。保存失败时不会接受或转发新连接。
func (c *Client) startPort(s *link.Socket, id string, b *binding) {
	c.fwd.bindings[id] = b
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		slots := make(chan struct{}, 64)
		for {
			tcp, e := b.listener.AcceptTCP()
			if e != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				c.workers.Add(1)
				go func() {
					defer c.workers.Done()
					defer func() { <-slots }()
					leave := c.enterActive()
					if leave == nil {
						tcp.Close()
						return
					}
					defer leave()
					link.OpenTCP(b.ctx, s, id, tcp)
				}()
			default:
				tcp.Close()
			}
		}
	}()
}

// 替换仅允许由用户明确确认的离线映射。重新向飞牛核对，避免弹窗期间提供端恢复或新授权被撤销。
func (c *Client) checkReplacement(ctx context.Context, id, previous string, port int) error {
	if previous == id || !validKey.MatchString(previous) || port < 1 || port > 65535 || c.fwd.prefs.Bindings[previous] != port || c.fwd.bindings[previous] != nil {
		return errors.New("原映射已变化，请刷新后再试")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dir, err := c.directory(ctx, c.peer)
	if err != nil || dir.UID != c.fwd.uid || dir.Profile != c.fwd.profile {
		return errors.New("无法核对当前账号的连接，已保留原映射")
	}
	available := false
	for _, row := range dir.Services {
		if row.ID == previous {
			return errors.New("旧连接已恢复在线，已保留原映射")
		}
		if row.ID == id && row.TCP {
			available = true
		}
	}
	if !available {
		return errors.New("新连接已离线或授权已撤销，已保留原映射")
	}
	return nil
}
func (c *Client) mapPort(ctx context.Context, id string, port int, gen uint64, replaceID string) error {
	st := c.status()
	if !c.unified || !st.Online || gen != st.Generation || c.fwd.prefsError || c.fwd.profile == "" || !validKey.MatchString(id) {
		return errors.New("当前连接已变化，请刷新")
	}
	old := c.fwd.bindings[id]
	prefs := c.fwd.prefs
	prefs.Bindings = maps.Clone(prefs.Bindings)
	if prefs.Bindings == nil {
		prefs.Bindings = map[string]int{}
	}
	if replaceID != "" {
		if err := c.checkReplacement(ctx, id, replaceID, port); err != nil {
			return err
		}
		delete(prefs.Bindings, replaceID)
	}
	var next *binding
	if port == 0 {
		if prefs.Bindings[id] == 0 {
			return errors.New("尚未映射")
		}
		delete(prefs.Bindings, id)
	} else {
		ok := false
		for _, v := range c.fwd.remote {
			if v.ID == id && v.TCP {
				ok = true
			}
		}
		for _, v := range c.fwd.saved {
			if v.ID == id {
				ok = false
			}
		}
		if !ok {
			return errors.New("请选择在线的远端 TCP 连接")
		}
		if port == prefs.Bindings[id] && old != nil {
			return nil
		}
		for other, n := range prefs.Bindings {
			if id != other && n == port {
				return errors.New("此端口已分配给其他连接")
			}
		}
		if len(prefs.Bindings) >= 128 && prefs.Bindings[id] == 0 {
			return errors.New("本机映射达到上限")
		}
		var err error
		next, err = c.reservePort(port)
		if err != nil {
			return err
		}
		prefs.Bindings[id] = port
	}
	if c.fwd.storage != "" && saveLocal(c.deviceFile(), prefs) != nil {
		if next != nil {
			next.stop()
		}
		return errors.New("保存本机端口设置失败")
	}
	if old != nil {
		old.stop()
		delete(c.fwd.bindings, id)
	}
	if next != nil {
		c.startPort(c.peer, id, next)
	}
	c.fwd.prefs = prefs
	return nil
}
func (c *Client) syncPorts(s *link.Socket) {
	if c.fwd.bindings == nil {
		c.fwd.bindings = map[string]*binding{}
	}
	online := map[string]bool{}
	for _, row := range c.fwd.remote {
		if row.TCP {
			online[row.ID] = true
		}
	}
	for _, row := range c.fwd.saved {
		delete(online, row.ID)
	}
	for id, b := range c.fwd.bindings {
		if !online[id] {
			b.stop()
			delete(c.fwd.bindings, id)
		}
	}
	for id, port := range c.fwd.prefs.Bindings {
		if online[id] && c.fwd.bindings[id] == nil {
			b, e := c.reservePort(port)
			if e != nil {
				c.fwd.warning = "无法恢复本机端口 " + strconv.Itoa(port) + "，请更换端口。"
				continue
			}
			c.startPort(s, id, b)
		}
	}
}

// 仅请操作系统选择回环端口。返回前关闭试占用的套接字，用户确认时由 mapPort 再次申请。
func (c *Client) suggestPort(id string, gen uint64) (int, error) {
	st := c.status()
	if !c.unified || !st.Online || gen != st.Generation || c.fwd.prefsError || !validKey.MatchString(id) {
		return 0, errors.New("当前连接已变化，请刷新")
	}
	c.forwardStatus(&st)
	found := false
	blocked := map[int]bool{}
	for _, item := range st.Forwards {
		if item.ID == id && item.Online && item.TCP && !item.Local {
			found = true
		}
		if item.MappedPort > 0 {
			blocked[item.MappedPort] = true
		}
	}
	if !found {
		return 0, errors.New("请选择在线的远端 TCP 连接")
	}
	for range 8 {
		ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			break
		}
		n := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		addr := "127.0.0.1:" + strconv.Itoa(n)
		for _, v := range c.fwd.saved {
			if v.Target == addr {
				blocked[n] = true
			}
		}
		if !blocked[n] && addr != c.addr {
			return n, nil
		}
	}
	return 0, errors.New("未找到可用端口，请手动输入")
}
