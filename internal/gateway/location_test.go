package gateway

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fngitlink/internal/link"
)

func TestLocationMigration(t *testing.T) {
	home := t.TempDir()
	initial := filepath.Join(home, "app", "probes")
	destParent := filepath.Join(home, "指定的目录")
	if e := os.MkdirAll(destParent, 0700); e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(destParent, "FnGitLink-data")
	boot := func() *Location {
		l, e := OpenLocation(initial, destParent)
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	l := boot()
	if l.Activate() != initial {
		t.Fatal("install moved data")
	}
	files := []string{"1000/a.git/objects/pack/pack-file.pack", "1000/a.git/fngit.json", "1002/b.git/fngit-members.json", "1002/b.git/lfs/objects/3e/66/file", ".key", "1000/a.git/assets/build.dat", "1000/a.git/uploads/unfinished"}
	for _, f := range files {
		p := filepath.Join(initial, f)
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(f), 0600); e != nil {
			t.Fatal(e)
		}
	}
	g := NewEmbedded(initial)
	g.SetLocation(l)
	req := func(admin, action, target string, origin bool) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"Action": action, "Dest": target, "Current": initial})
		method := "POST"
		if action == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, link.Base+"/v1/location", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Trim-Userid", "1000")
		for _, h := range strings.Split(admin, ",") {
			r.Header.Add("X-Trim-Isadmin", h)
		}
		if origin {
			r.Header.Set("X-FnGit-Origin", "https://nas.invalid")
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	if strings.Contains(req("false", "", "", true).Body.String(), initial) {
		t.Fatal("leaked path")
	}
	if !strings.Contains(req("true", "", "", true).Body.String(), "FnGitLink-data") {
		t.Fatal("no option")
	}
	for _, h := range []string{"true,true", "false", "", "1"} {
		if req(h, "schedule", dest, true).Code != 403 {
			t.Fatal("accepted forged admin", h)
		}
	}
	if req("true", "schedule", dest, false).Code != 403 || req("true", "schedule", dest+"-elsewhere", true).Code != 409 {
		t.Fatal("accepted unsafe request")
	}
	if req("true", "schedule", dest, true).Code != 200 || req("true", "cancel", "", true).Code != 200 || boot().Activate() != initial {
		t.Fatal("cancel failed")
	}
	if req("true", "schedule", dest, true).Code != 200 || g.root != initial {
		t.Fatal("plan affected live database")
	}
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("destination used before restart")
	}
	if boot().Activate() != dest || boot().Activate() != dest {
		t.Fatal("restart didn't preserve location")
	}
	for _, root := range []string{initial, dest} {
		for _, f := range files {
			b, e := os.ReadFile(filepath.Join(root, f))
			if e != nil || string(b) != f {
				t.Fatal("lost data", root, f)
			}
		}
	}
	if _, e := OpenLocation(initial, ""); e == nil {
		t.Fatal("should not fall back after access revoked")
	}
	if e := os.Rename(dest, dest+"-offline"); e != nil {
		t.Fatal(e)
	}
	if _, e := OpenLocation(initial, destParent); e == nil {
		t.Fatal("started with unavailable volume")
	}
}
func TestLocationDestinationChanged(t *testing.T) {
	home := t.TempDir()
	initial := filepath.Join(home, "app", "probes")
	parent := filepath.Join(home, "data")
	if e := os.Mkdir(parent, 0700); e != nil {
		t.Fatal(e)
	}
	l, e := OpenLocation(initial, parent)
	if e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(parent, "FnGitLink-data")
	if e = l.schedule(target); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(target, 0700); e != nil {
		t.Fatal(e)
	}
	if l.Activate() != initial || l.state.Pending != "" || !strings.Contains(l.state.Result, "失败") {
		t.Fatal("overwrote existing directory")
	}
	unsafe, e := OpenLocation(initial, initial)
	if e != nil {
		t.Fatal(e)
	}
	if unsafe.schedule(filepath.Join(initial, "FnGitLink-data")) == nil {
		t.Fatal("recursive copy accepted")
	}
}
