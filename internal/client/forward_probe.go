package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"fngitlink/internal/link"
)

// 只允许当前账号列表中已发布的链接。快照固定连接，等待服务响应时不占用控制锁。
func (c *Client) probePeer(id string) *link.Socket {
	if !validKey.MatchString(id) {
		return nil
	}
	c.actions.Lock()
	defer c.actions.Unlock()
	st := c.status()
	c.forwardStatus(&st)
	for _, row := range st.Forwards {
		if row.Online && row.ID == id {
			return c.peer
		}
	}
	return nil
}

func (c *Client) probeForward(ctx context.Context, id string, models bool) string {
	s := c.probePeer(id)
	if s == nil {
		return "链接未发布或连接已断开，请刷新列表。"
	}
	return probeService(ctx, s, id, models)
}

func probeService(ctx context.Context, s *link.Socket, id string, models bool) string {
	method, path := http.MethodHead, "/"
	if models {
		method, path = http.MethodGet, "/v1/models"
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, method, "http://link/f/"+id+path, nil)
	start := time.Now()
	// 单次请求，不带调用端凭据，不跟随重定向。
	res, err := s.Transport.RoundTrip(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return path + " 检测超时，请检查通道或服务负载。"
		}
		return path + " 请求中断，请检查两端连接。"
	}
	defer res.Body.Close()
	detail := probeDetail(res, models)
	if ctx.Err() == context.DeadlineExceeded {
		detail = "读取响应超时"
	}
	return fmt.Sprintf("%s %s · HTTP %d · %d ms · %s", method, path, res.StatusCode, time.Since(start).Milliseconds(), detail)
}

func probeDetail(res *http.Response, models bool) string {
	switch res.StatusCode {
	case 401, 403:
		return "已响应，请在调用客户端配置服务鉴权或检查权限"
	case 502:
		return "请检查提供端的服务是否启动、端口是否正确"
	case 503:
		return "请检查提供端助手、链接发布状态和服务负载"
	}
	switch {
	case res.StatusCode >= 500:
		return "服务异常，请检查提供端"
	case res.StatusCode >= 400 && models:
		return "请检查服务是否支持此模型接口及访问权限"
	case res.StatusCode >= 400:
		return "服务已响应，根路径可能不支持 HEAD"
	case res.StatusCode >= 300:
		return "服务已响应，检测不会跟随跳转"
	case !models:
		return "服务已响应"
	}
	const maxSize = 1 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))
	if err != nil {
		return "模型列表读取中断"
	}
	if len(body) > maxSize {
		return "响应超过 1 MiB，已停止检测"
	}
	var list struct{ Data []struct{ ID string } }
	if json.Unmarshal(body, &list) != nil || list.Data == nil {
		return "未识别到兼容的模型列表"
	}
	for _, item := range list.Data {
		if item.ID == "" {
			return "模型列表缺少标识"
		}
	}
	return fmt.Sprintf("模型列表共 %d 项", len(list.Data))
}
