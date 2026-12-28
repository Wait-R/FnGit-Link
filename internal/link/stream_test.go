package link

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestEventBoundaries(t *testing.T) {
	src, dst := io.Pipe()
	defer dst.Close()
	body := newEventBody(t.Context(), src, 40*time.Millisecond)
	defer body.Close()
	read := bufio.NewReader(body)
	line := func(want string) {
		got, e := read.ReadString('\n')
		if got != want || e != nil {
			t.Fatalf("预期 %q 实际 %q %v", want, got, e)
		}
	}
	line(": keep-alive\n")
	line("\n")
	go func() {
		_, _ = io.WriteString(dst, "data: partial")
		time.Sleep(110 * time.Millisecond)
		_, _ = io.WriteString(dst, "-ok\r\n\r")
		_, _ = io.WriteString(dst, "\n")
	}()
	line("data: partial-ok\r\n")
	line("\r\n")
	line(": keep-alive\n")
	line("\n")
	dst.CloseWithError(io.ErrUnexpectedEOF)
	tail, err := io.ReadAll(read)
	if err != io.ErrUnexpectedEOF || bytes.Contains(tail, []byte("[DONE]")) {
		t.Fatal("错误地结束了截断流")
	}
}

func TestEventCleanup(t *testing.T) {
	for _, cancelRequest := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		src, dst := io.Pipe()
		body := newEventBody(ctx, src, time.Hour)
		if cancelRequest {
			cancel()
		} else {
			body.Close()
		}
		done := make(chan error, 1)
		go func() {
			_, err := dst.Write([]byte("x"))
			if err == nil {
				_, err = dst.Write([]byte("x"))
			}
			done <- err
		}()
		select {
		case <-time.After(2 * time.Second):
			t.Fatal("上游仍在等待")
		case <-done:
		}
		cancel()
		body.Close()
		dst.Close()
	}
	for _, kind := range []string{"application/x-ndjson", "text/event-stream", "application/json"} {
		for _, compressed := range []bool{false, true} {
			source := io.NopCloser(strings.NewReader("原文"))
			res := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {kind}}, ContentLength: -1, Body: source}
			if compressed {
				res.Header.Set("Content-Encoding", "gzip")
			} else {
				res.ContentLength = 6
			}
			prepareStream(t.Context(), res, time.Second)
			if res.Body != source {
				t.Fatal("不允许改写压缩或定长响应")
			}
		}
	}
}
