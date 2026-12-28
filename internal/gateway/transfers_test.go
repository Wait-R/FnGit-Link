package gateway

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"mime"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fngitlink/internal/link"
)

func TestReleaseTransfers(t *testing.T) {
	g := New(t.TempDir())
	root := filepath.Join(g.root, "1000")
	dir := filepath.Join(root, "Demo.git")
	if _, e := createRepository(root, "1000", command{Name: "Demo", Readme: true}); e != nil {
		t.Fatal(e)
	}
	if err := writeReleases(dir, []release{{Tag: "v1"}}); err != nil {
		t.Fatal(err)
	}
	request := func(uid, verb, path string, body io.Reader, slice string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(verb, "http://localhost"+link.Base+"/v1/"+path, body)
		req.Header.Set("X-Trim-Userid", uid)
		req.Header.Set("X-FnGit-Origin", "http://localhost")
		if slice != "" {
			req.Header.Set("Range", slice)
		}
		rr := httptest.NewRecorder()
		g.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("wanted %d got %d %s: %.160s", want, rr.Code, path, rr.Body.String())
		}
		return rr
	}
	file := "版本 包 + 01.bin"
	q := "?owner=1000&name=Demo&tag=v1&file=" + url.QueryEscape(file)
	asset := "asset" + q
	data := append(bytes.Repeat([]byte("0123"), 1<<20), []byte("test")...)
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	id := strings.Repeat("e", 32)
	prefix := "upload" + q + fmt.Sprintf("&id=%s&size=%d&op=", id, len(data))
	part := func(action string, b io.Reader, want int, check string) {
		t.Helper()
		res := request("1000", "POST", prefix+action, b, "", want)
		if !strings.Contains(res.Body.String(), check) {
			t.Fatalf("%s got %s", action, res.Body.String())
		}
	}
	request("1001", "POST", prefix+"status", nil, "", 403)
	request("1001", "GET", "storage?owner=1000&name=Demo", nil, "", 403)
	request("1001", "GET", "sync?owner=1000&name=Demo", nil, "", 403)
	request("1000", "POST", prefix+"status&remove=1", nil, "", 400)
	part("status", nil, 200, "\"offset\":0")
	part("append&offset=0", io.LimitReader(bytes.NewReader(data), 4000), 400, "")
	part("append&offset=0", bytes.NewReader(data[:partBytes]), 200, "4194304")
	part("status", nil, 200, "4194304")
	part("verify&mode=digest&offset=0", nil, 200, fmt.Sprintf("%x", sha256.Sum256(data[:partBytes])))
	part("verify&offset=0", bytes.NewReader(data[:partBytes]), 200, "4194304")
	part("verify&offset=0", bytes.NewReader(make([]byte, partBytes)), 409, "文件内容不同")
	part("verify&offset=4194304", nil, 400, "无效")
	// Simulate the reply being lost. The server may acknowledge but must not
	// append the same block twice or replace the first block with a new body.
	part("append&offset=0", bytes.NewReader([]byte("different")), 200, "4194304")
	part("finish", nil, 409, "")
	request("1000", "GET", asset, nil, "", 404)
	part("append&offset=4194304", bytes.NewReader(data[partBytes:]), 200, "4194308")
	hold := g.locks.take("meta/"+dir, true, false)
	part("finish", nil, 409, "")
	hold()
	part("finish", nil, 200, "\"ok\":true")
	part("finish", nil, 200, "\"done\":true")
	usage := request("1000", "GET", "storage?owner=1000&name=Demo", nil, "", 200).Body.String()
	if !strings.Contains(usage, "\"Bytes\":4194308") || !strings.Contains(usage, "\"partials\":{\"Count\":0") {
		t.Fatal(usage)
	}
	get := request("1000", "GET", asset+"&digest="+digest, nil, "", 200)
	kind, args, e := mime.ParseMediaType(get.Header().Get("Content-Disposition"))
	if e != nil || kind != "attachment" || args["filename"] != file || !bytes.Equal(data, get.Body.Bytes()) {
		t.Fatal("download identity")
	}
	if got := request("1000", "HEAD", asset, nil, "", 200); got.Body.Len() != 0 || got.Header().Get("ETag") != "\""+digest+"\"" {
		t.Fatal("HEAD")
	}
	if got := request("1000", "GET", asset, nil, "bytes=4194304-", 206); got.Body.String() != "test" || got.Header().Get("Content-Range") != "bytes 4194304-4194307/4194308" {
		t.Fatal("range")
	}
	request("1000", "GET", asset, nil, "bytes=5000000-", 416)
	request("1000", "POST", asset+"&remove=1&digest="+digest, nil, "", 200)
	request("1000", "POST", asset, strings.NewReader("new"), "", 200)
	request("1000", "GET", asset+"&digest="+digest, nil, "", 412)
	request("1000", "GET", asset, nil, "", 200)
	part("finish", nil, 409, "")
	prefix = strings.Replace(prefix, "file="+url.QueryEscape(file), "file=b.bin", 1)
	part("append&offset=0", bytes.NewReader(data[:partBytes]), 200, "4194304")
	part("cancel", nil, 200, "")
	part("status", nil, 200, "\"offset\":0")
	part("append&offset=0", bytes.NewReader(data[:partBytes]), 200, "4194304")
	files, err := os.ReadDir(filepath.Join(dir, partialFolder))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	old := time.Now().Add(-25 * time.Hour)
	if e := os.Chtimes(filepath.Join(dir, partialFolder, files[0].Name()), old, old); e != nil {
		t.Fatal(e)
	}
	g.expireUploads(dir)
	part("status", nil, 200, "\"offset\":0")
	prefix = strings.Replace(prefix, "size=4194308", "size=0", 1)
	part("finish", nil, 200, "\"ok\":true")
}
