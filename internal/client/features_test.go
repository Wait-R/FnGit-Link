package client

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"fngitlink/internal/link"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollaborationWithLFS(t *testing.T) {
	if _, e := exec.LookPath("git-lfs"); e != nil {
		t.Skip("git-lfs required")
	}
	s := nas(t)
	_, a := pair(t, s, "1000")
	cache := t.TempDir()
	_, b := pairWithStorage(t, s, "1001", cache)
	api := func(uid, method, path, body string, status int) string {
		t.Helper()
		req, e := http.NewRequest(method, s.URL+link.Base+"/v1/"+path, strings.NewReader(body))
		must(t, e)
		req.Header.Set("Origin", s.URL)
		req.Header.Set("X-FnGit-Origin", s.URL)
		req.Header.Set("X-Trim-Userid", uid)
		req.Header.Set("Content-Type", "application/json")
		res, e := http.DefaultClient.Do(req)
		must(t, e)
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != status {
			t.Fatalf("%s %s: got %d want %d %s", uid, path, res.StatusCode, status, raw)
		}
		return string(raw)
	}
	const project = "repository?owner=1000"
	const view = project + "&name=Team"
	member := func(role string) {
		api("1000", "POST", project, `{"Name":"Team","Action":"member","User":"1001","Role":"`+role+`"}`, 200)
	}
	for _, uid := range []string{"1000", "1001"} {
		api(uid, "POST", "repositories", `{"Name":"Team","Action":"create","Readme":true}`, 200)
	}
	api("1001", "GET", view, "", 404)
	member("read")
	if !strings.Contains(api("1001", "GET", "repositories", "", 200), `"Shared":true`) {
		t.Fatal("shared repo not listed")
	}
	api("1001", "POST", project, `{"Name":"Team","Action":"ticket","Kind":"issues","Title":"Access"}`, 403)
	dir := t.TempDir()
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	const path = "/git/1000/Team.git"
	git := func(at string, args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-c", "user.email=test@example.invalid", "-c", "user.name=QA", "-c", "credential.helper=", "-c", "core.autocrlf=false", "-c", "http.proxy="}, args...)...)
		cmd.Dir = at
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ALLOW_PROTOCOL=http", "GIT_TERMINAL_PROMPT=0", "NO_PROXY=127.0.0.1")
		raw, e := cmd.CombinedOutput()
		return strings.TrimSpace(string(raw)), e
	}
	run := func(at string, args ...string) string {
		t.Helper()
		s, e := git(at, args...)
		if e != nil {
			t.Fatalf("%v %v %s", args, e, s)
		}
		return s
	}
	stable := "https://gateway.invalid/stable-id" + link.Base + path
	run(dir, "clone", "-c", "url."+a+path+".insteadOf="+stable, stable, "one")
	if run(one, "config", "--get", "remote.origin.url") != stable || run(one, "remote", "get-url", "origin") != a+path {
		t.Fatal("wrong repository-local rewrite")
	}
	run(one, "lfs", "install", "--local")
	run(one, "lfs", "track", "*.bin")
	size := 1 << 18
	if os.Getenv("FNGIT_LARGE") == "1" {
		size = 10 << 20
	}
	buf := bytes.Repeat([]byte("test\x00binary"), size)
	t.Logf("LFS round trip %d bytes", len(buf))
	must(t, os.WriteFile(filepath.Join(one, "sample.bin"), buf, 0600))
	run(one, "add", ".")
	run(one, "commit", "-m", "binary")
	if !strings.Contains(run(one, "show", "HEAD:sample.bin"), fmt.Sprintf("oid sha256:%x", sha256.Sum256(buf))) {
		t.Fatal("no pointer")
	}
	run(one, "push", "origin", "main")
	run(dir, "clone", "-c", "url."+b+path+".insteadOf="+stable, stable, "two")
	run(two, "lfs", "install", "--local")
	run(two, "lfs", "pull")
	run(two, "lfs", "fsck")
	actual, e := os.ReadFile(filepath.Join(two, "sample.bin"))
	must(t, e)
	if !bytes.Equal(buf, actual) {
		t.Fatal("different LFS payload")
	}
	if _, e := git(two, "push", "origin", "HEAD:denied"); e == nil {
		t.Fatal("read-only push")
	}
	res, e := http.Post(b+path+"/info/lfs/objects/batch", "application/vnd.git-lfs+json", strings.NewReader(`{"operation":"upload","objects":[]}`))
	must(t, e)
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("read-only LFS %d", res.StatusCode)
	}
	member("discuss")
	if _, e := git(two, "push", "origin", "HEAD:denied"); e == nil {
		t.Fatal("discussion push")
	}
	res, e = http.Post(b+path+"/info/lfs/objects/batch", "application/vnd.git-lfs+json", strings.NewReader(`{"operation":"upload","objects":[]}`))
	must(t, e)
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("discussion LFS %d", res.StatusCode)
	}
	api("1001", "POST", project, `{"Name":"Team","Action":"ticket","Kind":"pulls","Title":"bad"}`, 403)
	api("1000", "POST", project, `{"Name":"Team","Action":"member","User":"1001","Role":"write","Confirm":"read"}`, 409)
	member("write")
	api("1001", "POST", project, `{"Name":"Team","Action":"member","User":"1002","Role":"write"}`, 403)
	api("1001", "POST", "sync?owner=1000", `{"Action":"now","Name":"Team"}`, 400)
	api("1001", "POST", project, `{"Name":"Team","Action":"ticket","Kind":"issues","Title":"Access"}`, 200)
	api("1000", "POST", project, `{"Name":"Team","Action":"comment","Number":1,"Body":"测试"}`, 200)
	api("1001", "POST", project, `{"Name":"Team","Action":"state","Number":1,"State":"closed"}`, 200)
	api("1001", "POST", project, `{"Name":"Team","Action":"state","Number":1,"State":"open"}`, 200)
	run(two, "switch", "-c", "feature")
	must(t, os.WriteFile(filepath.Join(two, "added.txt"), []byte("change"), 0600))
	run(two, "add", "added.txt")
	run(two, "commit", "-m", "Change")
	const protect = `{"Name":"Team","Action":"protect","Confirm":"main"}`
	api("1001", "POST", project, protect, 403)
	api("1000", "POST", project, protect, 200)
	if out, e := git(two, "push", "origin", "HEAD:main"); e == nil || !strings.Contains(out, "hidden ref") {
		t.Fatal("default branch should be protected", out)
	}
	run(two, "push", "-u", "origin", "feature")
	if !strings.Contains(api("1001", "GET", view+"&view=find&ref=feature", "", 200), "added.txt") {
		t.Fatal("missing indexed path")
	}
	api("1001", "POST", project, `{"Name":"Team","Action":"ticket","Kind":"pulls","Title":"Proposal","Base":"main","Head":"feature"}`, 200)
	merge := func() string {
		t.Helper()
		var detail struct{ HeadID, BaseID, Patch string }
		must(t, json.Unmarshal([]byte(api("1000", "GET", view+"&view=ticket&number=2", "", 200)), &detail))
		if !strings.Contains(detail.Patch, "added.txt") {
			t.Fatalf("missing patch: %+v", detail)
		}
		return fmt.Sprintf(`{"Name":"Team","Action":"merge","Number":2,"HeadID":"%s","BaseID":"%s"}`, detail.HeadID, detail.BaseID)
	}
	stale := merge()
	review := func() string { return strings.Replace(merge(), "merge", "approve", 1) }
	api("1001", "POST", project, review(), 403)
	api("1000", "POST", project, stale, 409)
	api("1000", "POST", project, review(), 200)
	run(two, "commit", "--allow-empty", "-m", "Later changes")
	run(two, "push")
	api("1000", "POST", project, stale, 409)
	api("1000", "POST", project, merge(), 409)
	api("1000", "POST", project, review(), 200)
	api("1000", "POST", project, merge(), 200)
	api("1000", "POST", project, strings.Replace(protect, "protect", "unprotect", 1), 200)
	run(one, "pull", "--ff-only")
	if run(one, "rev-parse", "HEAD") != run(two, "rev-parse", "HEAD") {
		t.Fatal("merge not published")
	}
	run(one, "tag", "v1")
	run(one, "push", "--tags")
	api("1000", "POST", project, `{"Name":"Team","Action":"release","Tag":"v1"}`, 200)
	asset := "asset?owner=1000&name=Team&tag=v1&file=snapshot.bin"
	api("1001", "POST", asset, "unsafe", 403)
	api("1000", "POST", asset, "valid", 200)
	api("1000", "POST", asset, "replace", 409)
	if api("1001", "GET", asset, "", 200) != "valid" {
		t.Fatal("asset corrupted")
	}
	getFile := func(action, hash, device string, want int) string {
		t.Helper()
		payload, err := json.Marshal(map[string]string{"action": action, "owner": "1000", "name": "Team", "origin": device, "tag": "v1", "file": "snapshot.bin", "digest": hash})
		must(t, err)
		req, err := http.NewRequest("POST", b+"/api", bytes.NewReader(payload))
		must(t, err)
		req.Header.Set("Origin", b)
		req.Header.Set("X-FnGit-UI", "1")
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		must(t, err)
		if action == "release-file" && want == 200 && res.Header.Get("X-FnGit-Resumed") != "2" {
			t.Fatal("expected 2-byte resume", res.StatusCode, res.Header.Get("X-FnGit-Resumed"))
		}
		if res.StatusCode != want {
			t.Fatalf("%s status %d %s", action, res.StatusCode, raw)
		}
		return string(raw)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("valid")))
	member("discuss")
	if index := getFile("release-files", "", s.URL, 200); !strings.Contains(index, digest) || strings.Contains(index, "UploadKey") {
		t.Fatal("unexpected asset list", index)
	}
	partial := releasePart(cache, s.URL, "1000", "Team", "v1", "snapshot.bin", digest)
	must(t, os.MkdirAll(filepath.Dir(partial), 0700))
	must(t, os.WriteFile(partial, []byte("va"), 0600))
	if !strings.Contains(getFile("release-files", "", s.URL, 200), `"Saved":2`) {
		t.Fatal("missing partial in task list")
	}
	if getFile("release-file", digest, s.URL, 200) != "valid" {
		t.Fatal("download corrupted")
	}
	if _, e := os.Stat(partial); !os.IsNotExist(e) {
		t.Fatal("finished partial retained")
	}
	getFile("release-file", strings.Repeat("f", 64), s.URL, 412)
	getFile("release-file", "", s.URL, 400)
	getFile("release-file", digest, s.URL+"/other", 409)
	api("1000", "POST", project, `{"Name":"Team","Action":"ticket","Kind":"issues","Title":"Other"}`, 200)
	api("1001", "POST", project, `{"Name":"Team","Action":"ticket","Kind":"issues","Title":"Own"}`, 200)
	api("1001", "POST", project, `{"Name":"Team","Action":"comment","Number":2,"Body":"review"}`, 200)
	api("1001", "POST", project, `{"Name":"Team","Action":"state","Number":4,"State":"closed"}`, 200)
	api("1001", "POST", project, `{"Name":"Team","Action":"editTicket","Number":3,"Title":"changed"}`, 403)
	api("1001", "POST", project, `{"Name":"Team","Action":"state","Number":3,"State":"closed"}`, 403)
	api("1001", "POST", project, `{"Name":"Team","Action":"state","Number":2,"State":"closed"}`, 403)
	api("1001", "POST", project, `{"Name":"Team","Action":"leave","Confirm":"read"}`, 409)
	api("1001", "POST", project, `{"Name":"Team","Action":"leave","Confirm":"discuss"}`, 200)
	api("1001", "GET", view, "", 404)
	member("read")
	member("remove")
	getFile("release-files", "", s.URL, 404)
	getFile("release-file", digest, s.URL, 404)
	api("1001", "GET", asset, "", 404)
	api("1001", "GET", view, "", 404)
	if _, e := git(two, "fetch"); e == nil {
		t.Fatal("access after revoke")
	}
	api("1000", "POST", asset+"&remove=1&digest=stale", "", 409)
	api("1000", "POST", asset+fmt.Sprintf("&remove=1&digest=%x", sha256.Sum256([]byte("valid"))), "", 200)
	api("1000", "GET", asset, "", 404)
}
