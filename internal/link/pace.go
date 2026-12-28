package link

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 一个实例对应一个共享额度。轮到的流最多发送一小块，然后重新排队。
// 不积攒空闲额度，也不在底层套接字或复用器的全局写锁上等待。
type Pacer struct {
	once          sync.Once
	turn          chan struct{}
	next          time.Time // 仅持有 turn 时访问
	limit         atomic.Int64
	priorityUntil atomic.Int64
}

func ValidRate(kib int) bool { return kib == 0 || (kib >= 16 && kib <= 1048576) }
func (p *Pacer) Set(kib int) { p.limit.Store(int64(kib)) }
func (p *Pacer) Rate() int   { return int(p.limit.Load()) }
func (p *Pacer) Priority() {
	if p.Rate() > 0 {
		p.priorityUntil.Store(time.Now().Add(time.Second).UnixNano())
	}
}
func (p *Pacer) effective() int {
	rate := p.Rate()
	if time.Now().UnixNano() < p.priorityUntil.Load() {
		rate = rate * 3 / 4
	}
	return rate
}

// 每轮约 25 ms，上限 32 KiB。取消的请求不预扣之后的时间。
func (p *Pacer) take(ctx context.Context, size int) (int, error) {
	if size == 0 || p.Rate() == 0 {
		return size, ctx.Err()
	}
	p.once.Do(func() { p.turn = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case p.turn <- struct{}{}:
	}
	defer func() { <-p.turn }()
	if delay := time.Until(p.next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-timer.C:
		}
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	speed := int64(p.effective()) * 1024
	if speed == 0 {
		return size, nil
	}
	n := min(size, 32<<10, int(speed/40))
	p.next = time.Now().Add(time.Duration(int64(n) * int64(time.Second) / speed))
	return n, nil
}

type pacedWriter struct {
	http.ResponseWriter
	pace    *Pacer
	ctx     context.Context
	free    int
	forward bool
}

func (w *pacedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *pacedWriter) Flush()                      { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func StreamType(value string) bool {
	typ, _, _ := strings.Cut(value, ";")
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "text/event-stream", "application/x-ndjson", "application/jsonl", "application/ndjson":
		return true
	}
	return false
}

func (w *pacedWriter) Write(data []byte) (int, error) {
	if w.pace.Rate() == 0 {
		return w.ResponseWriter.Write(data)
	}
	if w.forward && StreamType(w.Header().Get("Content-Type")) {
		w.pace.Priority()
		return w.ResponseWriter.Write(data)
	}
	total := 0
	for len(data) > 0 {
		size := min(w.free, len(data))
		if size > 0 {
			w.pace.Priority()
			w.free -= size
		} else {
			n, err := w.pace.take(w.ctx, len(data))
			if err != nil {
				return total, err
			}
			size = n
		}
		n, err := w.ResponseWriter.Write(data[:size])
		total += n
		if err != nil {
			return total, err
		}
		if n != size {
			return total, io.ErrShortWrite
		}
		data = data[n:]
	}
	return total, nil
}

// Git 协商和普通 API 响应优先，超过 32 KiB 的 pack 或普通 HTTP 响应再进入大文件队列。
func (p *Pacer) Git(w http.ResponseWriter, r *http.Request, route string) http.ResponseWriter {
	if route == "/git-upload-pack" {
		return &pacedWriter{ResponseWriter: w, ctx: r.Context(), pace: p, free: 32 << 10}
	}
	if r.Method == "GET" && strings.HasPrefix(route, "/info/lfs/objects/") && !strings.HasSuffix(route, "/batch") {
		return p.Bulk(w, r)
	}
	p.Priority()
	return w
}
func (p *Pacer) Forward(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	return &pacedWriter{ResponseWriter: w, ctx: r.Context(), pace: p, forward: true, free: 32 << 10}
}
func (p *Pacer) Bulk(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	return &pacedWriter{ResponseWriter: w, ctx: r.Context(), pace: p}
}

type pacedReader struct {
	src  io.Reader
	pace *Pacer
	ctx  context.Context
}

func (r pacedReader) Read(buf []byte) (int, error) {
	n, err := r.src.Read(buf)
	for left := n; left > 0; {
		size, e := r.pace.take(r.ctx, left)
		if e != nil {
			return 0, e
		}
		left -= size
	}
	return n, err
}
func (p *Pacer) Reader(ctx context.Context, src io.Reader) io.Reader {
	return pacedReader{src, p, ctx}
}
