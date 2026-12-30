package client

import (
	"context"
	"errors"
	"fngitlink/internal/link"
	"maps"
	"net"
	"strconv"
)

// 只监听当前电脑回环地址。每次接受连接均由飞牛端按账号、服务类型和分享状态重新授权。
type binding struct {
	listener *net.TCPListener
	cancel   context.CancelFunc
}

func (b *binding) stop() { b.cancel(); b.listener.Close() }
func (c *Client) listenPort(s *link.Socket, id string, port int) (*binding, error) {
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
	b := &binding{ln, cancel}
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		slots := make(chan struct{}, 64)
		for {
			tcp, e := ln.AcceptTCP()
			if e != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				c.workers.Add(1)
				go func() { defer c.workers.Done(); defer func() { <-slots }(); link.OpenTCP(ctx, s, id, tcp) }()
			default:
				tcp.Close()
			}
		}
	}()
	return b, nil
}
func (c *Client) mapPort(id string, port int, gen uint64) error {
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
		next, err = c.listenPort(c.peer, id, port)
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
		c.fwd.bindings[id] = next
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
			b, e := c.listenPort(s, id, port)
			if e != nil {
				c.fwd.warning = "无法恢复本机端口 " + strconv.Itoa(port) + "，请更换端口。"
				continue
			}
			c.fwd.bindings[id] = b
		}
	}
}
