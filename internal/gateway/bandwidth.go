package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"fngitlink/internal/link"
)

const bandwidthFile = ".fngit-bandwidth.json"

func (g *Gateway) loadBandwidth() {
	data, err := os.ReadFile(filepath.Join(g.root, bandwidthFile))
	var rate int
	if err == nil && json.Unmarshal(data, &rate) == nil && link.ValidRate(rate) {
		g.pace.Set(rate)
	}
}

func (g *Gateway) bandwidth(w http.ResponseWriter, r *http.Request) {
	if len(r.Header.Values("X-Trim-Isadmin")) != 1 || r.Header.Get("X-Trim-Isadmin") != "true" {
		problem(w, 403, "仅限飞牛管理员")
		return
	}
	switch r.Method {
	case "GET":
	case "POST":
		if _, ok := pageOrigin(r); !ok || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			problem(w, 403, "请在应用页面操作")
			return
		}
		var in struct{ Rate *int }
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF || in.Rate == nil || !link.ValidRate(*in.Rate) {
			problem(w, 400, "请输入 0 或 16 至 1048576 之间的整数")
			return
		}
		defer g.locks.take("bandwidth", true, false)()
		if saveJSON(g.root, bandwidthFile, *in.Rate) != nil {
			problem(w, 500, "无法保存限速设置")
			return
		}
		g.pace.Set(*in.Rate)
	default:
		problem(w, 405, "请求方式不支持")
		return
	}
	jsonReply(w, map[string]int{"rate": g.pace.Rate()})
}
