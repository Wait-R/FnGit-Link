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
