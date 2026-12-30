package link

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Traffic 在飞牛中转点按原规则共享。Sent 从服务发往访问者，Received 方向相反。
type Traffic struct {
	mu       sync.Mutex
	up, down Pacer
	day      int
	daily    Usage
	slots    [6]sample
}
type sample struct{ sec, sent, received int64 }

func (t *Traffic) Limit(rate int) { t.up.Set(rate); t.down.Set(rate) }
func (t *Traffic) rollover(now time.Time) {
	day := now.Year()*1000 + now.YearDay()
	if t.day != day {
		t.day = day
		t.daily = Usage{Active: t.daily.Active, Last: t.daily.Last}
	}
}
func (t *Traffic) start() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.rollover(now)
	t.daily.Active++
	t.daily.Requests++
	t.daily.Last = now.Unix()
}
func (t *Traffic) done() { t.mu.Lock(); t.daily.Active--; t.mu.Unlock() }
func (t *Traffic) record(sent bool, n int) {
	if n <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.rollover(now)
	sec := now.Unix()
	bucket := &t.slots[sec%6]
	if bucket.sec != sec {
		*bucket = sample{sec: sec}
	}
	if sent {
		bucket.sent += int64(n)
		t.daily.Sent += int64(n)
	} else {
		bucket.received += int64(n)
		t.daily.Received += int64(n)
	}
}

// 只在启动阶段恢复当日汇总。在线连接和瞬时速率不跨进程恢复。
func (t *Traffic) Restore(v Usage) {
	t.rollover(time.Now())
	t.daily = Usage{Sent: v.Sent, Received: v.Received, Requests: v.Requests, Last: v.Last}
}
func (t *Traffic) Snapshot() *Usage {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.rollover(now)
	result := t.daily
	for _, v := range t.slots {
		if d := now.Unix() - v.sec; d >= 0 && d < 5 {
			result.SendSpeed += v.sent
			result.ReceiveSpeed += v.received
		}
	}
	result.SendSpeed /= 5
	result.ReceiveSpeed /= 5
	return &result
}

type transferKey struct{}
type transfer struct {
	t      *Traffic
	global *Pacer
}

func trafficFor(ctx context.Context) *transfer {
	m, _ := ctx.Value(transferKey{}).(*transfer)
	return m
}

// HTTP 在正文边界处理，升级连接只在帧或双向数据流处处理一次。
func (t *Traffic) Track(w http.ResponseWriter, r *http.Request, global *Pacer, tcp bool) (http.ResponseWriter, *http.Request, func()) {
	t.start()
	m := &transfer{t, global}
	ctx := context.WithValue(r.Context(), transferKey{}, m)
	r = r.WithContext(ctx)
	if !tcp {
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = &countBody{r.Body, ctx, m}
		}
		w = &countResponse{w, ctx, m}
	}
	return w, r, t.done
}

// 双向各自限速。全站 HTTP 优先策略仍由 Forward 执行，TCP 与网页升级通道另计全站上行。
func (m *transfer) send(ctx context.Context, data []byte, sent, upgraded bool, write func([]byte) (int, error)) (int, error) {
	if m == nil || len(data) == 0 {
		return write(data)
	}
	pace := &m.t.down
	if sent {
		pace = &m.t.up
	}
	total := 0
	for len(data) > 0 {
		size, err := pace.take(ctx, len(data))
		if err != nil {
			return total, err
		}
		chunk := data[:size]
		for len(chunk) > 0 {
			n := len(chunk)
			if sent && upgraded && m.global != nil {
				n, err = m.global.take(ctx, n)
				if err != nil {
					return total, err
				}
			}
			used, e := write(chunk[:n])
			total += used
			m.t.record(sent, used)
			if e != nil {
				return total, e
			}
			if n != used {
				return total, io.ErrShortWrite
			}
			chunk = chunk[n:]
		}
		data = data[size:]
	}
	return total, nil
}

type countResponse struct {
	http.ResponseWriter
	ctx context.Context
	m   *transfer
}

func (w *countResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *countResponse) Write(data []byte) (int, error) {
	return w.m.send(w.ctx, data, true, false, w.ResponseWriter.Write)
}

type countBody struct {
	io.ReadCloser
	ctx context.Context
	m   *transfer
}

func (b *countBody) Read(p []byte) (int, error) {
	if rate := b.m.t.down.Rate(); rate > 0 {
		p = p[:min(len(p), rate*1024/40)]
	}
	n, e := b.ReadCloser.Read(p)
	if n > 0 {
		if _, err := b.m.send(b.ctx, p[:n], false, false, acceptBytes); err != nil {
			return 0, err
		}
	}
	return n, e
}
func acceptBytes(p []byte) (int, error) { return len(p), nil }

type countUpgrade struct {
	io.ReadWriteCloser
	ctx context.Context
	m   *transfer
}

func (w *countUpgrade) Write(p []byte) (int, error) {
	return w.m.send(w.ctx, p, false, true, w.ReadWriteCloser.Write)
}
func (w *countUpgrade) Read(p []byte) (int, error) {
	for _, pace := range []*Pacer{&w.m.t.up, w.m.global} {
		if pace != nil {
			if rate := pace.Rate(); rate > 0 {
				p = p[:min(len(p), rate*1024/40)]
			}
		}
	}
	n, e := w.ReadWriteCloser.Read(p)
	if n > 0 {
		if _, err := w.m.send(w.ctx, p[:n], true, true, acceptBytes); err != nil {
			return 0, err
		}
	}
	return n, e
}

// 目标只能取自提供端已保存的回环地址。HTTP 不跟随跳转，TCP 不写入数据。
func Reachable(ctx context.Context, address string, tcp bool) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if tcp {
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp4", address)
		if err != nil {
			return "down"
		}
		c.Close()
		return "tcp"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "http://"+address+"/", nil)
	if err != nil {
		return "down"
	}
	res, err := LocalTransport.RoundTrip(req)
	if err != nil {
		return "down"
	}
	res.Body.Close()
	return "HTTP " + strconv.Itoa(res.StatusCode)
}
