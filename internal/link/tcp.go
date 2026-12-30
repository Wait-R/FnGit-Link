package link

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// 仅在已经配对的多路通道内升级。请求只含服务标识，远端不能指定地址。
// 空二进制帧代表单向 EOF，支持发完请求后半关闭并继续等待响应的 TCP 客户端。
const frameSize = 32 << 10

type endpoint struct {
	tcp *net.TCPConn
	ws  *websocket.Conn
}

func (e endpoint) close() {
	if e.tcp != nil {
		e.tcp.Close()
	} else {
		e.ws.CloseNow()
	}
}
func (e endpoint) read(ctx context.Context, buf []byte) ([]byte, error) {
	if e.tcp != nil {
		n, err := e.tcp.Read(buf)
		if n > 0 {
			return buf[:n], nil
		}
		if err == io.EOF {
			return nil, nil
		}
		return nil, err
	}
	typ, data, err := e.ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	if typ != websocket.MessageBinary {
		return nil, errors.New("TCP 数据帧无效")
	}
	return data, nil
}
func (e endpoint) write(ctx context.Context, data []byte) error {
	if e.tcp != nil {
		if len(data) == 0 {
			return e.tcp.CloseWrite()
		}
		_, err := e.tcp.Write(data)
		return err
	}
	return e.ws.Write(ctx, websocket.MessageBinary, data)
}
func pipeTCP(ctx context.Context, a, b endpoint) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	m := trafficFor(ctx)
	copyFrame := func(from, to endpoint, sent bool) error {
		buf := make([]byte, frameSize)
		for {
			data, err := from.read(ctx, buf)
			if err != nil {
				return err
			}
			_, err = m.send(ctx, data, sent, true, func(p []byte) (int, error) {
				if e := to.write(ctx, p); e != nil {
					return 0, e
				}
				return len(p), nil
			})
			if err != nil {
				return err
			}
			if len(data) == 0 {
				return nil
			}
		}
	}
	done := make(chan error, 2)
	go func() { done <- copyFrame(a, b, false) }()
	go func() { done <- copyFrame(b, a, true) }()
	n := 0
wait:
	for n < 2 {
		select {
		case err := <-done:
			n++
			if err != nil {
				break wait
			}
		case <-ctx.Done():
			break wait
		}
	}
	stop()
	a.close()
	b.close()
	for ; n < 2; n++ {
		<-done
	}
}
func dialPort(ctx context.Context, s *Socket, id string) (endpoint, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := &http.Client{Transport: s.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	h := http.Header{}
	h.Set(ShareHeader, id)
	c, _, err := websocket.Dial(ctx, "ws://link/tcp/"+id, &websocket.DialOptions{HTTPClient: client, HTTPHeader: h})
	if err != nil {
		return endpoint{}, err
	}
	c.SetReadLimit(frameSize)
	return endpoint{ws: c}, nil
}

func OpenTCP(ctx context.Context, s *Socket, id string, local *net.TCPConn) {
	remote, err := dialPort(ctx, s, id)
	if err != nil {
		local.Close()
		return
	}
	pipeTCP(ctx, endpoint{tcp: local}, remote)
}
func AcceptTCP(w http.ResponseWriter, r *http.Request, peer *Socket, id, local string) {
	if r.Method != "GET" || r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Origin") != "" {
		http.Error(w, "无效的 TCP 通道", 400)
		return
	}
	var e endpoint
	var err error
	if peer != nil {
		e, err = dialPort(r.Context(), peer, id)
	} else {
		var conn net.Conn
		conn, err = (&net.Dialer{Timeout: 5 * time.Second}).DialContext(r.Context(), "tcp4", local)
		if err == nil {
			e.tcp = conn.(*net.TCPConn)
		}
	}
	if err != nil {
		http.Error(w, "目标端口不可用", 502)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		e.close()
		return
	}
	c.SetReadLimit(frameSize)
	pipeTCP(r.Context(), endpoint{ws: c}, e)
}
