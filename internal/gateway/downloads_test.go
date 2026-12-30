package gateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fngitlink/internal/link"
)

func TestHelperDownloads(t *testing.T) {
	g := NewEmbedded(t.TempDir())
	bin := t.TempDir()
	call := func(method, path, uid, part string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, link.Base+"/v1/helpers"+path, nil)
		if uid != "" {
			r.Header.Set("X-Trim-Userid", uid)
		}
		if part != "" {
			r.Header.Set("Range", part)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	if call("GET", "", "10", "").Code != 503 {
		t.Fatal("unpackaged build")
	}
	body := [][]byte{[]byte("EXE-test"), []byte("ELF-test")}
	for i, file := range []string{"FnGit-Link.exe", "fngit-link-linux-amd64"} {
		if e := os.WriteFile(filepath.Join(bin, file), body[i], 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := g.LoadHelpers(bin, "0.3.1-1"); e != nil {
		t.Fatal(e)
	}
	if call("GET", "", "", "").Code != 401 {
		t.Fatal("download index authentication")
	}
	index := call("GET", "", "10", "")
	var got downloads
	if json.Unmarshal(index.Body.Bytes(), &got) != nil || got.Version != "0.3.1-1" || len(got.Packages) != 2 || strings.Contains(index.Body.String(), bin) {
		t.Fatal(index.Body.String())
	}
	for i, p := range got.Packages {
		path := "/" + p.Name
		digest := sha256.Sum256(body[i])
		if p.SHA256 != hex.EncodeToString(digest[:]) || p.Size != int64(len(body[i])) {
			t.Fatal(p)
		}
		if call("GET", path, "", "").Code != 401 || call("POST", path, "10", "").Code != 405 {
			t.Fatal("access control")
		}
		actual := call("GET", path, "10", "")
		if actual.Code != 200 || !bytes.Equal(actual.Body.Bytes(), body[i]) || actual.Header().Get("Content-Disposition") != "attachment; filename=\""+p.Name+"\"" {
			t.Fatal("incorrect download", actual.Code)
		}
		head := call("HEAD", path, "10", "")
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
			t.Fatal("incorrect HEAD")
		}
		partial := call("GET", path, "10", "bytes=1-3")
		if partial.Code != 206 || !bytes.Equal(partial.Body.Bytes(), body[i][1:4]) {
			t.Fatal("incorrect byte range")
		}
	}
	for _, path := range []string{"/missing", "/../fngitlink", "/windows", "/FnGit-Link.exe", "/fngit-link-linux-amd64", "/test/extra"} {
		if call("GET", path, "10", "").Code != 404 {
			t.Fatal("unexpected download", path)
		}
	}
	if e := os.WriteFile(filepath.Join(bin, "FnGit-Link.exe"), []byte("replaced file"), 0600); e != nil {
		t.Fatal(e)
	}
	if call("GET", "/"+got.Packages[0].Name, "10", "").Code != 503 {
		t.Fatal("modified download")
	}
}
func TestUnifiedReleaseVersions(t *testing.T) {
	root := t.TempDir()
	bin := t.TempDir()
	body := []byte("builtin-windows-client")
	if err := os.WriteFile(filepath.Join(bin, "FnGateway.exe"), body, 0600); err != nil {
		t.Fatal(err)
	}
	g := NewUnified(root, "#1000")
	g.SetServerRelease("0.3.1")
	if err := g.LoadHelpers(bin, "0.3.0-2"); err != nil {
		t.Fatal(err)
	}
	if g.releaseVersion() != "0.3.1" {
		t.Fatalf("飞牛服务端版本应独立为 0.3.1，实际 %q", g.releaseVersion())
	}
	req := httptest.NewRequest("GET", link.GatewayBase+"/v1/helpers", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var index downloads
	if err := json.Unmarshal(w.Body.Bytes(), &index); err != nil || index.Version != "0.3.0-2" || len(index.Packages) != 1 {
		t.Fatalf("推荐下载版本应与飞牛版本分开: %s", w.Body.String())
	}
	if index.Packages[0].Name != "FnGateway-0.3.0-2-windows-x64.exe" {
		t.Fatal(index.Packages[0].Name)
	}
	dl := httptest.NewRequest("GET", link.GatewayBase+"/v1/helpers/"+index.Packages[0].Name, nil)
	dl.Header.Set("X-Trim-Userid", "1000")
	dw := httptest.NewRecorder()
	g.ServeHTTP(dw, dl)
	if dw.Code != 200 || !bytes.Equal(dw.Body.Bytes(), body) {
		t.Fatal("内置客户端应保持可下载")
	}
	// 飞牛页面显示服务端版本，不是内置或推荐客户端版本。
	port := httptest.NewRequest("GET", link.GatewayBase+"/v1/ports", nil)
	port.Header.Set("X-Trim-Userid", "1000")
	port.Header.Set("X-Trim-Isadmin", "true")
	pw := httptest.NewRecorder()
	g.ServeHTTP(pw, port)
	if pw.Code != 200 {
		t.Fatal(pw.Code, pw.Body.String())
	}
	var dash portDashboard
	if err := json.Unmarshal(pw.Body.Bytes(), &dash); err != nil || dash.Version != "0.3.1" {
		t.Fatalf("界面版本应为飞牛端版本: %s", pw.Body.String())
	}
}
