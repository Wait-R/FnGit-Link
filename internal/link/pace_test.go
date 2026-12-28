package link

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestSharedRate(t *testing.T) {
	var p Pacer
	p.Set(160)
	req := httptest.NewRequest("GET", "/", nil)
	start := time.Now()
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := httptest.NewRecorder()
			b := bytes.Repeat([]byte{42}, 64<<10)
			if _, err := p.Bulk(out, req).Write(b); err != nil || !bytes.Equal(b, out.Body.Bytes()) {
				t.Error("内容不一致")
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	t.Logf("并发三路共 192 KiB，耗时 %v，合计 %.1f KiB/s", elapsed, 192/elapsed.Seconds())
	if elapsed < 1130*time.Millisecond || elapsed > 4*time.Second {
		t.Fatal("共享带宽异常")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := io.Copy(io.Discard, p.Reader(ctx, bytes.NewReader([]byte("x")))); err != context.Canceled {
		t.Fatal("取消未传递")
	}
	p.Set(0)
	if !ValidRate(0) || ValidRate(-1) || ValidRate(1) || ValidRate(1048577) {
		t.Fatal("上限检查")
	}
}

func TestPriority(t *testing.T) {
	var p Pacer
	p.Set(160)
	req := httptest.NewRequest("GET", "/", nil)
	out := httptest.NewRecorder()
	w := p.Git(out, req, "/info/refs")
	if w != out || p.effective() != 120 {
		t.Fatal("协商未优先")
	}
	if _, ok := p.Git(out, req, "/info/lfs/objects/batch").(*pacedWriter); ok {
		t.Fatal("批次协商被限速")
	}
	if _, ok := p.Git(out, req, "/info/lfs/objects/abcdef").(*pacedWriter); !ok {
		t.Fatal("对象未限速")
	}
	for _, kind := range []string{"text/event-stream; charset=utf-8", "application/x-ndjson"} {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", kind)
		begin := time.Now()
		if _, e := p.Forward(rec, req).Write(make([]byte, 128<<10)); e != nil || time.Since(begin) > 500*time.Millisecond {
			t.Fatal("流式被限速")
		}
	}
	out = httptest.NewRecorder()
	begin := time.Now()
	if _, e := p.Git(out, req, "/git-upload-pack").Write(make([]byte, 96<<10)); e != nil || time.Since(begin) < 350*time.Millisecond {
		t.Fatal("大包未转入限速队列")
	}
}
