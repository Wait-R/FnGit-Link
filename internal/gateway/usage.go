package gateway

import (
	"context"
	"log"
	"maps"
	"strings"
	"time"

	"fngitlink/internal/link"
)

// 流量快照独立于账号与授权文件，只写有变化的当日计数，不记录请求内容。
const usageFile = "gateway-usage.json"

type usageFileData struct {
	Day  string
	Rows map[string]link.Usage
}

func (g *Gateway) loadUsage() {
	var saved usageFileData
	if readJSON(g.root, usageFile, &saved) != nil || saved.Day != time.Now().Format(time.DateOnly) {
		return
	}
	for k, v := range saved.Rows {
		uid, id, _ := strings.Cut(k, "/")
		if !uidPattern.MatchString(uid) || !keyPattern.MatchString(id) || v.Sent < 0 || v.Received < 0 || v.Requests < 0 {
			continue
		}
		g.meter(uid, id).traffic.Restore(v)
	}
}
func (g *Gateway) usageSnapshot() usageFileData {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := usageFileData{Day: time.Now().Format(time.DateOnly), Rows: map[string]link.Usage{}}
	for k, m := range g.meters {
		v := *m.traffic.Snapshot()
		if v.Requests == 0 && v.Sent == 0 && v.Received == 0 {
			uid, id, _ := strings.Cut(k, "/")
			if !m.checking && v.Active == 0 && g.localByID(uid, id) == nil && g.forwards[k].owner == nil && v.Last < time.Now().Add(-24*time.Hour).Unix() {
				delete(g.meters, k)
			}
			continue
		}
		v.Active = 0
		v.SendSpeed = 0
		v.ReceiveSpeed = 0
		out.Rows[k] = v
	}
	return out
}
func (g *Gateway) UsageLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var prev usageFileData
	for {
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
		cur := g.usageSnapshot()
		if (len(cur.Rows) > 0 || len(prev.Rows) > 0) && (prev.Day != cur.Day || !maps.Equal(prev.Rows, cur.Rows)) {
			if saveJSON(g.root, usageFile, cur) == nil {
				prev = cur
			} else {
				log.Print("无法保存网关流量统计")
			}
		}
		if ctx.Err() != nil {
			return
		}
	}
}
