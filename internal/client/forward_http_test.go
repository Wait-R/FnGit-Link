package client

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestStreamCancel(t *testing.T) {
	srv := nas(t)
	_, a := pair(t, srv, "1000")
	_, b := pair(t, srv, "1000")
	var calls atomic.Int32
	stopped := make(chan struct{})
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("模型请求未禁用压缩")
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("X-Accel-Buffering", "yes")
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(6 * time.Second):
		}
	}))
	defer mock.Close()
	out := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":%q}`, mock.URL), 200)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", b+"/f/"+out.Forwards[0].ID+"/v1/chat/completions", bytes.NewBufferString("{}"))
	must(t, err)
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	if res.Header.Get("X-Accel-Buffering") != "no" {
		t.Error("缺少流式响应头")
	}
	buf := make([]byte, len("data: first\n\n"))
	_, err = io.ReadFull(res.Body, buf)
	must(t, err)
	cancel()
	res.Body.Close()
	select {
	case <-stopped:
	case <-time.After(4 * time.Second):
		t.Fatal("取消没有传递到模型服务")
	}
	if calls.Load() != 1 {
		t.Fatal("重复提交了推理请求")
	}
}

func TestForwardHTTP(t *testing.T) {
	nasServer := nas(t)
	_, a := pair(t, nasServer, "1000")
	_, b := pair(t, nasServer, "1000")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Referer() != "" {
			t.Error("来源地址泄露给了目标服务")
		}
		switch r.URL.Path {
		case "/start":
			w.Header().Set("Location", "/v1/models?detail=1")
			w.WriteHeader(307)
		case "/local":
			w.Header().Set("Location", "http://"+r.Host+"/v1/models#test")
			w.WriteHeader(302)
		case "/nested/sub/redirect":
			w.Header().Set("Location", "../../team%2Fmodel?name=a%2Bb#ok")
			w.WriteHeader(301)
		case "/outside":
			w.Header().Set("Location", "https://other.invalid/target")
			w.WriteHeader(302)
		case "/stream":
			controller := http.NewResponseController(w)
			if controller.EnableFullDuplex() != nil {
				t.Error("模拟服务无法开启双工")
				return
			}
			if _, e := io.CopyN(w, r.Body, 4096); e == nil {
				_ = controller.Flush()
				_, _ = io.Copy(w, r.Body)
			}
		default:
			fmt.Fprint(w, r.RequestURI)
		}
	}))
	defer mock.Close()
	out := operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":%q}`, mock.URL), 200)
	prefix := "/f/" + out.Forwards[0].ID
	httpClient := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Run("路径编码", func(t *testing.T) {
		path := "/v1/models/team%2Fmodel%20a?tag=a%2Bb"
		res, err := httpClient.Get(b + prefix + path)
		must(t, err)
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		must(t, err)
		if string(got) != path {
			t.Errorf("转发改变了路径 %q", got)
		}
	})
	t.Run("跳转", func(t *testing.T) {
		for input, want := range map[string]string{"/start": prefix + "/v1/models?detail=1", "/local": prefix + "/v1/models#test", "/outside": "https://other.invalid/target", "/nested/sub/redirect": prefix + "/team%2Fmodel?name=a%2Bb#ok"} {
			res, err := httpClient.Get(b + prefix + input)
			must(t, err)
			res.Body.Close()
			if res.Header.Get("Location") != want {
				t.Errorf("%s 跳转未正确处理", input)
			}
		}
	})
	t.Run("客户端自动跟随", func(t *testing.T) {
		client := &http.Client{Timeout: 5 * time.Second}
		res, err := client.Get(b + prefix + "/start")
		must(t, err)
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		must(t, err)
		if res.StatusCode != 200 || string(got) != "/v1/models?detail=1" {
			t.Fatalf("固定链接内跟随跳转失败 %d", res.StatusCode)
		}
	})
	t.Run("拦截跨链接和浏览器来源", func(t *testing.T) {
		for _, h := range []http.Header{
			{"Referer": {b + prefix + "X/"}},
			{"Referer": {a + prefix + "/"}},
			{"Referer": {b + prefix + "/"}, "Origin": {b}},
			{"Referer": {b + prefix + "/"}, "Sec-Fetch-Mode": {"navigate"}},
			{"Referer": {b + prefix + "/", b + prefix + "/"}},
		} {
			req, err := http.NewRequest("GET", b+prefix+"/", nil)
			must(t, err)
			req.Header = h
			res, err := httpClient.Do(req)
			must(t, err)
			res.Body.Close()
			if res.StatusCode != 403 {
				t.Fatal("错误接受了非本链接的客户端跳转")
			}
		}
	})
	t.Run("双工", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		data := bytes.Repeat([]byte("s"), 8192)
		rd, wr := io.Pipe()
		defer wr.Close()
		req, err := http.NewRequestWithContext(ctx, "POST", b+prefix+"/stream", rd)
		must(t, err)
		req.ContentLength = int64(len(data))
		go func() { _, _ = wr.Write(data[:4096]) }()
		res, err := httpClient.Do(req)
		if err != nil {
			t.Fatal("尚未上传完毕时没有收到服务端首块响应")
		}
		defer res.Body.Close()
		got := make([]byte, len(data))
		_, err = io.ReadFull(res.Body, got[:4096])
		must(t, err)
		_, err = wr.Write(data[4096:])
		must(t, err)
		wr.Close()
		_, err = io.ReadFull(res.Body, got[4096:])
		must(t, err)
		if !bytes.Equal(got, data) {
			t.Fatal("双工请求数据不一致")
		}
	})
}
