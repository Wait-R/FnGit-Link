package client

import (
	"bytes"
	"encoding/json"
	"fngitlink/internal/link"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryLifecycle(t *testing.T) {
	srv := nas(t)
	_, a := pair(t, srv, "1000")
	_, b := pair(t, srv, "1000")
	_, other := pair(t, srv, "1001")
	call := func(endpoint, uid, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req, err := http.NewRequest(method, srv.URL+link.Base+endpoint, strings.NewReader(body))
		must(t, err)
		req.Header.Set("X-Trim-Userid", uid)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", srv.URL)
			req.Header.Set("X-FnGit-Origin", srv.URL)
		}
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		must(t, err)
		if resp.StatusCode != status {
			t.Fatalf("%s: got %d, want %d: %.300s", endpoint, resp.StatusCode, status, raw)
		}
		return string(raw)
	}
	contains := func(s, part string) {
		t.Helper()
		if !strings.Contains(s, part) {
			t.Fatalf("missing %s in %.600s", part, s)
		}
	}
	add := func(body string, status int) { t.Helper(); call("/v1/repositories", "1000", body, status) }
	update := func(extra string, status int) {
		t.Helper()
		call("/v1/repository", "1000", `{"Name":"Orchid",`+extra+"}", status)
	}
	read := func(extra string) string {
		t.Helper()
		return call("/v1/repository?name=Orchid"+extra, "1000", "", 200)
	}
	for _, n := range []string{"../x", "abc.git", "a..b", "CON", "a\\b", "x y", "probe", "abc."} {
		raw, _ := json.Marshal(map[string]string{"Name": n, "Action": "create"})
		add(string(raw), 400)
	}
	add(`{"Action":"create","Name":"Orchid","Readme":true,"Ignore":true,"Description":"A test"}`, 200)
	add(`{"Action":"create","Name":"orchid"}`, 409)
	add(`{"Action":"create","Name":"Notes"}`, 200)
	call("/v1/repository?name=Orchid", "1001", "", 404)
	contains(read(""), "README.md")
	contains(read("&view=file&path=README.md"), "Orchid")
	contains(read("&view=history"), "初始化仓库")
	contains(read("&view=diff"), "README.md")
	update(`"Action":"branch","Ref":"main","Branch":"feat/nav"`, 200)
	update(`"Action":"branch","Ref":"main","Branch":"feat/nav"`, 409)
	contains(read("&ref="+url.QueryEscape("feat/nav")), "feat/nav")
	req, err := http.NewRequest("POST", a+"/api", bytes.NewBufferString(`{"action":"catalog"}`))
	must(t, err)
	req.Header.Set("Origin", a)
	req.Header.Set("X-FnGit-UI", "1")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	text, err := io.ReadAll(res.Body)
	res.Body.Close()
	must(t, err)
	contains(string(text), "Orchid")
	contains(string(text), "Notes")
	path := "/git/1000/Orchid.git"
	dir := t.TempDir()
	run := func(ok bool, cwd string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "http.proxy=", "-c", "credential.helper=", "-c", "http.followRedirects=false", "-c", "user.name=Tester", "-c", "user.email=test@example.invalid"}, args...)...)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
		raw, e := cmd.CombinedOutput()
		if (e == nil) != ok {
			t.Fatalf("git %v: %s %v", args, raw, e)
		}
		return strings.TrimSpace(string(raw))
	}
	run(false, dir, "ls-remote", other+path)
	run(false, dir, "ls-remote", a+"/git/1000/Missing.git")
	run(true, dir, "clone", a+path, "work")
	work := filepath.Join(dir, "work")
	must(t, os.Mkdir(filepath.Join(work, "src"), 0700))
	must(t, os.WriteFile(filepath.Join(work, "src", "app.go"), []byte("package main\n"), 0600))
	run(true, work, "add", ".")
	run(true, work, "commit", "-m", "add source")
	run(true, work, "push")
	contains(read("&view=history"), "add source")
	contains(read("&view=diff"), "+package main")
	contains(read("&view=file&path=src%2Fapp.go"), "package main")
	if run(true, dir, "ls-remote", b+"/git/1000/Notes.git") != "" {
		t.Fatal("repository isolation failed")
	}
	run(true, dir, "clone", b+path, "second")
	run(true, filepath.Join(dir, "second"), "fsck", "--full")
	update(`"Action":"edit","Description":"Updated"`, 200)
	contains(read(""), "Updated")
	update(`"Action":"archive"`, 200)
	run(true, dir, "ls-remote", a+path)
	run(true, work, "commit", "--allow-empty", "-m", "after archive")
	run(false, work, "push")
	update(`"Action":"restore"`, 200)
	run(true, work, "push")
	update(`"Action":"trash","Confirm":"other"`, 400)
	update(`"Action":"trash","Confirm":"Orchid"`, 200)
	run(false, dir, "ls-remote", a+path)
	update(`"Action":"restore"`, 200)
	contains(run(true, dir, "ls-remote", b+path), run(true, work, "rev-parse", "HEAD"))
}
