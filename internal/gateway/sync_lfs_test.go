package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type lfsTransport func(*http.Request) (*http.Response, error)

func (f lfsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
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
	if err := r.transferLFS(t.Context(), dir, obj, true); err != nil || calls != 3 {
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
	if err := r.transferLFS(t.Context(), dir, lfsObject{item.SHA256, 4}, true); err == nil || err.Error() != "拒绝未知的 LFS 校验端点" || requests != 1 {
		t.Fatalf("校验预检未拒绝异常地址或错误未脱敏，执行了 %d 次请求", requests)
	}
}
