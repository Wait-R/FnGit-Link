//go:build windows && desktoptest

package client

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 使用临时 Edge 配置和自建 Manifest V3 扩展。无需登录或读取日常浏览器资料。
func TestUnifiedEdgeExtension(t *testing.T) {
	edge := os.Getenv("FNGATEWAY_EXTENSION_TEST_HOST")
	if edge == "" {
		t.Skip("使用 desktop/test-extension.ps1 启动隔离的 WebView2 测试")
	}
	nas := portalNAS(t, t.TempDir())
	_, a := portalClient(t, nas, "1000", t.TempDir())
	_, b := portalClient(t, nas, "1000", t.TempDir())
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"demo"}]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if r.Header.Get("Authorization") != "Bearer fixture" {
				http.Error(w, "auth", 401)
				return
			}
			if strings.Contains(string(body), "true") {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: begin\n\n")
				w.(http.Flusher).Flush()
				time.Sleep(80 * time.Millisecond)
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `{"answer":"ok"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer app.Close()
	operate(t, a, fmt.Sprintf(`{"action":"forward-add","target":"%d"}`, app.Listener.Addr().(*net.TCPAddr).Port), 200)
	st := serviceList(t, b)
	row := st.Forwards[0]
	ids := make(chan string, 1)
	results := make(chan string, 1)
	proceed := make(chan struct{})
	callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 256))
		switch r.URL.Path {
		case "/address":
			fmt.Fprint(w, row.WebURL)
		case "/start":
			select {
			case ids <- string(raw):
			case <-r.Context().Done():
				return
			}
			select {
			case <-proceed:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, row.WebURL)
		case "/result":
			select {
			case results <- string(raw):
			case <-r.Context().Done():
			}
		}
	}))
	defer callback.Close()
	ext := t.TempDir()
	must(t, os.WriteFile(filepath.Join(ext, "manifest.json"), []byte(`{"manifest_version":3,"name":"Gateway local check","version":"1.0","host_permissions":["http://127.0.0.1/*"]}`), 0600))
	js := `(async()=>{
 const report=(p,body)=>fetch("` + callback.URL + `/"+p,{method:'POST',body})
 let step='start'
 try{
 const url=await (await report('address','')).text()
 step='untrusted'
 const probe=()=>fetch(url+'v1/models',{headers:{Authorization:'Bearer fixture'}})
 const denied=await probe().catch(()=>null)
 if(denied&&denied.ok)throw Error('unexpected access')
 await report('start',chrome.runtime.id)
 step='approved models'
 const m=await probe()
 if(!m.ok||(await m.json()).data[0].id!=='demo')throw Error('models '+m.status)
 for(const stream of [false,true]){
  step=stream?'stream':'post'
  const r=await fetch(url+'v1/chat/completions',{method:'POST',headers:{'Content-Type':'application/json',Authorization:'Bearer fixture'},body:JSON.stringify({stream})})
  if(!r.ok)throw Error('post '+r.status)
  if(stream){const body=await r.text();if(!body.includes('begin')||!body.includes('[DONE]'))throw Error('sse')}
  else if((await r.json()).answer!=='ok')throw Error('json')
 }
 await report('result','ok')
 }catch(e){await report('result',step+' '+e.message)}
})()`
	must(t, os.WriteFile(filepath.Join(ext, "check.html"), []byte(`<!doctype html><script src="worker.js"></script>`), 0600))
	must(t, os.WriteFile(filepath.Join(ext, "worker.js"), []byte(js), 0600))
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	cmd := exec.CommandContext(ctx, edge, ext, t.TempDir())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stderr = os.Stderr
	defer cancel()
	input, err := cmd.StdinPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() {
		input.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
		time.Sleep(800 * time.Millisecond)
	}()
	select {
	case id := <-ids:
		if !extensionID.MatchString(id) {
			t.Fatal("未获得扩展 ID")
		}
		operate(t, b, fmt.Sprintf(`{"action":"extension","id":%q,"target":%q,"generation":%d}`, row.ID, id, st.Generation), 200)
		close(proceed)
	case <-ctx.Done():
		t.Fatal("扩展未启动")
	}
	select {
	case result := <-results:
		if result != "ok" {
			t.Fatal(result)
		}
	case <-ctx.Done():
		t.Fatal("扩展未返回结果")
	}
}
