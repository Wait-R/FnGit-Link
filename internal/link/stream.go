package link

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

// 提供端在 HTTP 服务的响应头已到达后维持 SSE 活性。只在事件之间插入注释，
// 不解析模型内容，不伪造结束标记，不重放可能已经产生推理的 POST。
func prepareStream(ctx context.Context, res *http.Response, interval time.Duration) {
	typ, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
	if !StreamType(typ) {
		return
	}
	res.Header.Set("X-Accel-Buffering", "no")
	res.Header.Set("Cache-Control", "no-store, no-transform")
	if !strings.EqualFold(strings.TrimSpace(typ), "text/event-stream") || res.StatusCode != 200 ||
		res.ContentLength >= 0 || res.Body == http.NoBody || res.Header.Get("Content-Encoding") != "" {
		return
	}
	res.Body = newEventBody(ctx, res.Body, interval)
}

type eventBody struct {
	io.ReadCloser
	stop context.CancelFunc
}

func (b *eventBody) Close() error {
	b.stop()
	return b.ReadCloser.Close()
}

func newEventBody(parent context.Context, src io.ReadCloser, interval time.Duration) io.ReadCloser {
	ctx, stop := context.WithCancel(parent)
	rd, wr := io.Pipe()
	// 两端均有背压。关闭消费者时同步关闭原响应，解除阻塞的读取。
	go func() {
		defer stop()
		defer src.Close()
		release := context.AfterFunc(ctx, func() { wr.CloseWithError(ctx.Err()) })
		defer release()
		type chunk struct {
			data []byte
			err  error
		}
		chunks := make(chan chunk)
		go func() {
			var buffers [2][16384]byte
			for i := 0; ; i = 1 - i {
				n, err := src.Read(buffers[i][:])
				select {
				case chunks <- chunk{buffers[i][:n], err}:
				case <-ctx.Done():
					return
				}
				if err != nil {
					return
				}
			}
		}()
		timer := time.NewTimer(interval)
		defer timer.Stop()
		// 保留最后四个字节的换行状态，能识别跨网络分片的 LF 和 CRLF。
		boundary := true
		var tail uint32
		for {
			select {
			case <-ctx.Done():
				wr.CloseWithError(ctx.Err())
				return
			case part := <-chunks:
				if len(part.data) > 0 {
					for _, v := range part.data[max(0, len(part.data)-4):] {
						tail = tail<<8 | uint32(v)
					}
					boundary = tail&0xffff == 0x0a0a || tail&0xffffff == 0x0a0d0a
					if _, err := wr.Write(part.data); err != nil {
						return
					}
					timer.Reset(interval)
				}
				if part.err != nil {
					wr.CloseWithError(part.err)
					return
				}
			case <-timer.C:
				if boundary {
					if _, err := io.WriteString(wr, ": keep-alive\n\n"); err != nil {
						return
					}
				}
				timer.Reset(interval)
			}
		}
	}()
	return &eventBody{rd, stop}
}
