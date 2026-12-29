package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type lfsTransport func(*http.Request) (*http.Response, error)

func (f lfsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestSyncLFSBatchError(t *testing.T) {
	r := newGitHub("example/demo", "fixture-only")
	dir := t.TempDir()
	obj := lfsObject{strings.Repeat("a", 64), 64}
	for _, code := range []int{404, 408, 429, 503} {
		r.client.Transport = lfsTransport(func(req *http.Request) (*http.Response, error) {
			defer req.Body.Close()
			out := fmt.Sprintf(`{"objects":[{"oid":"%s","size":64,"error":{"code":%d,"message":"private-output"}}]}`, obj.OID, code)
			return &http.Response{StatusCode: 200, Header: http.Header{"Retry-After": {"300"}}, Body: io.NopCloser(strings.NewReader(out))}, nil
		})
		now := time.Now().Unix()
		err := (&Gateway{}).transferLFS(t.Context(), r, dir, obj, false)
		c := syncConfig{Enabled: true}
		c.finishSync(err, now)
		if err == nil || c.Paused || c.Limited != (code == 429) || (c.RetryAt != 0) != (code != 404) || strings.Contains(c.Detail, "private-") {
			t.Fatalf("对象错误 %d 未正确归类，%s", code, c.Detail)
		}
		if code != 404 && c.RetryAt < now+300 {
			t.Fatal("未遵守对象重试等待时间")
		}
	}
}

func TestSyncLFSRecovery(t *testing.T) {
	dir, dst := t.TempDir(), t.TempDir()
	g := &Gateway{syncRuns: map[string]*syncActivity{dir: {}, dst: {}}}
	for _, path := range []string{dir, dst} {
		if err := saveJSON(path, syncFile, syncConfig{Enabled: true, Status: "running", Started: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	data := bytes.Repeat([]byte("fixture-"), 512*1024)
	item, err := saveBlob(dir, "lfs", bytes.NewReader(data), "", -1)
	if err != nil {
		t.Fatal(err)
	}
	obj := lfsObject{item.SHA256, item.Size}
	r := newGitHub("example/demo", "fixture-only")
	const store = "https://github-cloud.s3.amazonaws.com/sample"
	verify := "https://lfs.github.com/example/demo/objects/" + obj.OID + "/verify"
	cancelCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var batches, uploads, checks, downloads int
	r.client.Transport = lfsTransport(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			defer req.Body.Close()
		}
		ok := func(in io.Reader) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(in)}, nil
		}
		switch req.URL.String() {
		case r.gitURL + "/info/lfs/objects/batch":
			batches++
			var in struct{ Operation string }
			if json.NewDecoder(req.Body).Decode(&in) != nil {
				t.Fatal("无法读取批量请求")
			}
			actions := "{}"
			if in.Operation == "download" {
				actions = fmt.Sprintf(`{"download":{"href":"%s"}}`, store)
			} else if checks == 0 {
				actions = fmt.Sprintf(`{"upload":{"href":"%s"},"verify":{"href":"%s"}}`, store, verify)
			}
			return ok(strings.NewReader(fmt.Sprintf(`{"objects":[{"oid":%q,"size":%d,"actions":%s}]}`, obj.OID, obj.Size, actions)))
		case store:
			if req.Method == "GET" {
				downloads++
				if !strings.Contains(g.syncStatus(dst).Detail, "下载") {
					t.Fatal("未显示下载阶段")
				}
				if downloads == 1 {
					return ok(bytes.NewReader(data[:1024]))
				}
				return ok(bytes.NewReader(data))
			}
			uploads++
			if uploads == 1 {
				if _, err := io.CopyN(io.Discard, req.Body, obj.Size/2); err != nil {
					t.Fatal(err)
				}
				if detail := g.syncStatus(dir).Detail; !strings.Contains(detail, "上传") || !strings.Contains(detail, "50%") {
					t.Fatal("上传到一半时未显示单个对象进度")
				}
				cancel()
				return nil, req.Context().Err()
			}
			if b, err := io.ReadAll(req.Body); err != nil || !bytes.Equal(b, data) {
				t.Fatal("重新上传时内容不完整")
			}
			return ok(strings.NewReader(""))
		case verify:
			checks++
			v := g.syncStatus(dir)
			if req.Method != "POST" || !strings.Contains(v.Detail, "校验") || strings.Contains(v.Detail, "%") {
				t.Fatal("已读取的字节数不能当成校验成功")
			}
			return nil, io.ErrUnexpectedEOF // 模拟服务端已确认，回执丢失。
		default:
			t.Fatal("意外的 LFS 请求")
			return nil, nil
		}
	})
	if err := g.transferLFS(cancelCtx, r, dir, obj, true); err != context.Canceled || checks != 0 {
		t.Fatal("取消后仍然校验或错误进入退避")
	}
	if err := g.transferLFS(t.Context(), r, dir, obj, true); !hubInterrupted(err) || checks != 1 {
		t.Fatal("未识别丢失的校验回执")
	}
	if err := g.transferLFS(t.Context(), r, dir, obj, true); err != nil || batches != 3 || uploads != 2 || checks != 1 {
		t.Fatal("应先询问批量接口，避免重传已确认的对象")
	}
	if err := g.transferLFS(t.Context(), r, dst, obj, false); !hubInterrupted(err) {
		t.Fatal("未识别截断的下载")
	}
	if _, err := os.Stat(blobName(dst, "lfs", obj.OID)); !os.IsNotExist(err) {
		t.Fatal("截断的下载错误地成为有效对象")
	}
	for range 2 {
		if err := g.transferLFS(t.Context(), r, dst, obj, false); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(blobName(dst, "lfs", obj.OID)); err != nil || !bytes.Equal(b, data) || downloads != 2 || batches != 5 {
		t.Fatal("恢复后内容不完整或发生重复下载")
	}
}

// 只在进程内模拟真实的三段请求，禁止走外网。批量接口、对象存储和校验服务各用自己的请求头。
func TestSyncGitHubLFSVerify(t *testing.T) {
	dir := t.TempDir()
	data := bytes.Repeat([]byte("qa-data-"), 4096)
	item, err := saveBlob(dir, "lfs", bytes.NewReader(data), "", -1)
	if err != nil {
		t.Fatal(err)
	}
	obj := lfsObject{item.SHA256, item.Size}
	r := newGitHub("Example/Demo", "fixture-only")
	const store = "https://github-cloud.s3.amazonaws.com/alambic/media/test?signature=fixture"
	verify := "https://lfs.github.com/example/demo/objects/" + obj.OID + "/verify"
	calls := 0
	r.client.Transport = lfsTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		defer req.Body.Close()
		out := "{}"
		switch calls {
		case 1:
			if req.Method != "POST" || req.URL.String() != r.gitURL+"/info/lfs/objects/batch" {
				t.Fatal("未先请求仓库批量接口")
			}
			if user, pass, ok := req.BasicAuth(); !ok || user != "x-access-token" || pass != r.token {
				t.Fatal("批量接口认证不符")
			}
			out = fmt.Sprintf(`{"objects":[{"oid":"%s","size":%d,"actions":{"upload":{"href":"%s","header":{"Authorization":"storage-only"}},"verify":{"href":"%s","header":{"Authorization":"verify-only"}}}}]}`, obj.OID, obj.Size, store, verify)
		case 2:
			b, e := io.ReadAll(req.Body)
			if req.Method != "PUT" || req.URL.String() != store || req.Header.Get("Authorization") != "storage-only" || req.ContentLength != obj.Size || e != nil || !bytes.Equal(b, data) {
				t.Fatal("对象上传地址、独立授权或字节不符")
			}
		case 3:
			var got lfsObject
			if req.Method != "POST" || req.URL.String() != verify || req.Header.Get("Authorization") != "verify-only" || req.Header.Get("Content-Type") != lfsMime || json.NewDecoder(req.Body).Decode(&got) != nil || got != obj {
				t.Fatal("校验请求未绑定正确对象或串用上传授权")
			}
		default:
			t.Fatal("发生额外请求")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(out))}, nil
	})
	if err := (&Gateway{}).transferLFS(t.Context(), r, dir, obj, true); err != nil || calls != 3 {
		t.Fatalf("上传和校验应完成三次请求，实际 %d 次，错误 %v", calls, err)
	}
}

func TestSyncLFSVerifyScope(t *testing.T) {
	r := newGitHub("owner/demo", "fixture-only")
	oid := strings.Repeat("a", 64)
	origin := "https://lfs.github.com"
	path := "/owner/demo/objects/" + oid + "/verify"
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if r.validLFSAction(origin+path, method, oid) {
			t.Fatalf("不应允许 %s 访问校验服务", method)
		}
	}
	for _, bad := range []string{
		"http://lfs.github.com" + path, "https://lfs.github.com.other.invalid" + path, "https://user@lfs.github.com" + path,
		origin + ":443" + path, origin + path + "#other", origin + path + "/other", origin + "/other" + path,
		origin + strings.Replace(path, "owner", "other", 1), origin + strings.Replace(path, "demo", "other", 1),
		origin + strings.Replace(path, oid, strings.Repeat("b", 64), 1), origin + strings.Replace(path, "/demo", "%2Fdemo", 1),
	} {
		if r.validLFSAction(bad, "POST", oid) {
			t.Error("校验白名单接受了不匹配的请求")
		}
	}
	dir := t.TempDir()
	item, err := saveBlob(dir, "lfs", strings.NewReader("data"), "", -1)
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	r.client.Transport = lfsTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		if requests > 1 {
			t.Fatal("校验目标不匹配时不应发送文件")
		}
		defer req.Body.Close()
		data := fmt.Sprintf(`{"objects":[{"oid":"%s","size":4,"actions":{"upload":{"href":"https://github-cloud.s3.amazonaws.com/test"},"verify":{"href":"%s%s?signed=do-not-log"}}}]}`, item.SHA256, origin, path)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	if err := (&Gateway{}).transferLFS(t.Context(), r, dir, lfsObject{item.SHA256, 4}, true); err == nil || err.Error() != "拒绝未知的 LFS 校验端点" || requests != 1 {
		t.Fatalf("校验预检未拒绝异常地址或错误未脱敏，执行了 %d 次请求", requests)
	}
}
