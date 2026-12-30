package client

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fngitlink/internal/link"
)

// 配置按本机端口、NAS 和账号隔离。不读取系统设备名，不保存检测响应。
type devicePrefs struct {
	Bindings map[string]int `json:",omitempty"`
	Alias    string
	Watch    map[string]bool
}
type observation struct {
	at     time.Time
	report string
	cancel context.CancelFunc
}

func (c *Client) deviceFile() string {
	return filepath.Join(c.fwd.storage, "device-"+c.fwd.profile+"-"+c.fwd.uid+".json")
}

func (c *Client) loadDevice() {
	if c.fwd.storage == "" {
		return
	}
	data, e := os.ReadFile(c.deviceFile())
	if os.IsNotExist(e) {
		return
	}
	var prefs devicePrefs
	if e != nil || len(data) > 16384 || json.Unmarshal(data, &prefs) != nil || !link.ValidAlias(prefs.Alias) || len(prefs.Watch) > link.MaxForwards {
		c.fwd.prefsError = true
		return
	}
	if len(prefs.Bindings) > 128 {
		c.fwd.prefsError = true
		return
	}
	for id, port := range prefs.Bindings {
		if !validKey.MatchString(id) || port < 1 || port > 65535 {
			c.fwd.prefsError = true
			return
		}
	}
	for id, on := range prefs.Watch {
		if !validKey.MatchString(id) || !on {
			c.fwd.prefsError = true
			return
		}
	}
	c.fwd.prefs = prefs
}

func (c *Client) setDevice(ctx context.Context, action, name, id string, on bool, generation uint64) error {
	st := c.status()
	c.forwardStatus(&st)
	if !c.desktop || !st.Ready || st.Generation != generation || c.fwd.prefsError {
		return errors.New("设备状态已变化或配置不可用，请刷新列表")
	}
	next := c.fwd.prefs
	switch action {
	case "device-name":
		if len(st.Devices) == 0 {
			return errors.New("设备列表需要飞牛端 0.4.4 或更新版本")
		}
		next.Alias = strings.TrimSpace(name)
		if !link.ValidAlias(next.Alias) {
			return errors.New("设备名最多 24 个字符，不能包含控制字符")
		}
	case "forward-watch":
		allowed := false
		for _, row := range st.Forwards {
			if row.ID == id && (row.Online || !on) {
				allowed = true
				break
			}
		}
		if !allowed {
			return errors.New("请先刷新并选择已发布的服务")
		}
		next.Watch = maps.Clone(next.Watch)
		if next.Watch == nil {
			next.Watch = map[string]bool{}
		}
		if on {
			next.Watch[id] = true
		} else {
			delete(next.Watch, id)
		}
		if len(next.Watch) > link.MaxForwards {
			return errors.New("监测上限为 64 条，请先关闭不需要的监测")
		}
	case "watch-clear":
		next.Watch = nil
	}
	if c.fwd.storage == "" || saveLocal(c.deviceFile(), next) != nil {
		return errors.New("无法保存设备偏好")
	}
	c.fwd.prefs = next
	if action == "device-name" {
		return c.refreshForwards(ctx, c.peer)
	}
	c.checkServices()
	return nil
}

// 暂停或下线时先作废结果。即便旧探测稍后完成，也不能覆盖重新发布后的状态。
func (c *Client) forgetCheck(id string) {
	if v := c.fwd.checks[id]; v != nil && v.cancel != nil {
		v.cancel()
	}
	delete(c.fwd.checks, id)
}

// 由转发页的列表刷新触发。每条链接最多每分钟一次，同时最多三条，
// 不占用控制锁等待网络，也不会在断线后把旧结果写入新连接。
func (c *Client) checkServices() {
	st := c.status()
	c.forwardStatus(&st)
	if !c.desktop || !st.Ready || c.fwd.prefsError {
		return
	}
	live := map[string]bool{}
	for _, row := range st.Forwards {
		if row.Online && row.Watching {
			live[row.ID] = true
		}
	}
	if c.fwd.checks == nil {
		c.fwd.checks = map[string]*observation{}
	}
	busy := 0
	for id, v := range c.fwd.checks {
		if !live[id] {
			c.forgetCheck(id)
		} else if v.cancel != nil {
			busy++
		}
	}
	s := c.peer
	for id := range live {
		if busy >= 3 {
			break
		}
		if v := c.fwd.checks[id]; v != nil && (v.cancel != nil || time.Since(v.at) < time.Minute) {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		item := &observation{at: time.Now(), report: "正在监测…", cancel: cancel}
		c.fwd.checks[id] = item
		busy++
		c.workers.Add(1)
		go func() {
			defer c.workers.Done()
			defer cancel()
			report := probeService(ctx, s, id, false)
			c.actions.Lock()
			defer c.actions.Unlock()
			if c.peer == s && c.fwd.checks[id] == item {
				item.report = time.Now().Format("15:04:05") + " · " + report
				item.cancel = nil
			}
		}()
	}
}
