package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"fngitlink/internal/link"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A bare repository and a loopback HTTP API are the only remote endpoints.
func TestTwoWaySync(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) { testBoth(t, format) })
	}
}
func testBoth(t *testing.T, format string) {
	g := New(t.TempDir())
	if g.gitBin == "" {
		t.Skip("system Git required")
	}
	ctx := context.Background()
	root := filepath.Join(g.root, "1000")
	_, e := createRepository(root, "1000", command{Name: "Demo", Readme: true, ObjectFormat: format})
	if e != nil {
		t.Fatal(e)
	}
	dir, hub := filepath.Join(root, "Demo.git"), t.TempDir()
	git := func(at string, args ...string) string {
		t.Helper()
		s, e := g.gitLocal(ctx, at, args...)
		if e != nil {
			t.Fatalf("%v: %v", args, e)
		}
		return s
	}
	git(hub, "init", "--bare", "--initial-branch=main", "--object-format="+format)
	client := newGitHub("test/demo", "fake-fixture")
	client.local = true
	client.gitURL = hub
	var ghIssues []hubIssue
	var prs []hubIssue
	var ghComments []hubComment
	var versions []hubRelease
	var uploaded []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-fixture" {
			t.Error("authorization missing")
			w.WriteHeader(403)
			return
		}
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.Method + " " + r.URL.Path {
		case "GET /issues":
			reply(ghIssues)
		case "GET /pulls":
			reply(prs)
		case "GET /issues/comments":
			reply(ghComments)
		case "GET /releases":
			reply(versions)
		case "POST /issues":
			v := hubIssue{Number: 7, State: "open"}
			json.NewDecoder(r.Body).Decode(&v)
			ghIssues = append(ghIssues, v)
			reply(v)
		case "POST /pulls":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			v := hubIssue{Number: 8, State: "open", Title: body["title"], Body: body["body"]}
			v.Base.Ref = body["base"]
			v.Head.Ref = body["head"]
			v.Head.Repo.FullName = "test/demo"
			prs = append(prs, v)
			reply(v)
		case "POST /issues/7/comments":
			v := hubComment{ID: 100, Issue: "/issues/7"}
			json.NewDecoder(r.Body).Decode(&v)
			ghComments = append(ghComments, v)
			reply(v)
		case "PATCH /issues/7":
			json.NewDecoder(r.Body).Decode(&ghIssues[0])
			reply(ghIssues[0])
		case "POST /releases":
			v := hubRelease{ID: 10}
			json.NewDecoder(r.Body).Decode(&v)
			versions = append(versions, v)
			reply(v)
		case "POST /releases/10/assets":
			uploaded, _ = io.ReadAll(r.Body)
			v := hubAsset{ID: 13, Name: r.URL.Query().Get("name"), Size: int64(len(uploaded)), State: "uploaded", Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(uploaded))}
			versions[0].Assets = append(versions[0].Assets, v)
			reply(v)
		case "GET /releases/assets/17":
			io.WriteString(w, "received")
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	client.api = server.URL
	client.uploads = server.URL
	cfg, _ := loadSync(dir)
	cfg.run = &syncRun{}
	syncNow := func() {
		t.Helper()
		if e := g.syncProject(ctx, "1000", "Demo", dir, client, &cfg); e != nil {
			t.Fatal(e)
		}
	}
	base := git(dir, "rev-parse", "HEAD")
	git(dir, "branch", "topic")
	git(dir, "tag", "v1")
	blob, e := saveBlob(dir, "assets", strings.NewReader("test"), "", 4)
	if e != nil {
		t.Fatal(e)
	}
	blob.Name = "demo.txt"
	if e = writeReleases(dir, []release{{Tag: "v1", Title: "First", Commit: base, Assets: []attachment{blob}}}); e != nil {
		t.Fatal(e)
	}
	if e = saveTickets(dir, []ticket{{Kind: "issues", Title: "from nas", Number: 1, State: "open", Comments: []comment{{Body: "hello"}}}, {Kind: "pulls", Title: "from nas PR", Head: "topic", Base: "main", Number: 2, State: "open"}}); e != nil {
		t.Fatal(e)
	}
	syncNow()
	if git(hub, "rev-parse", "main") != base || git(hub, "rev-parse", "v1") != base || string(uploaded) != "test" || len(ghIssues) != 1 || len(prs) != 1 || len(ghComments) != 1 {
		t.Fatal("incomplete initial export")
	}
	add := func(at, file, content string) string {
		t.Helper()
		id, e := g.gitRun(ctx, at, nil, content, "hash-object", "-w", "--stdin")
		if e != nil {
			t.Fatal(e)
		}
		git(at, "read-tree", "main")
		git(at, "update-index", "--add", "--cacheinfo", "100644,"+id+","+file)
		commit := git(at, "commit-tree", git(at, "write-tree"), "-p", "main", "-m", "change")
		git(at, "update-ref", "refs/heads/main", commit)
		return commit
	}
	left, right := add(dir, "a", "left"), add(hub, "b", "right")
	git(hub, "branch", "other")
	git(hub, "tag", "v2")
	ghIssues[0].Title = "renamed on GitHub"
	ghIssues = append(ghIssues, hubIssue{Number: 20, Title: "incoming", State: "open"})
	ghComments = append(ghComments, hubComment{ID: 101, Body: "reply", Issue: "/issues/7"})
	prs[0].State = "closed"
	versions[0].Assets = append(versions[0].Assets, hubAsset{ID: 17, Name: "fromhub", Size: 8, State: "uploaded"})
	versions = append(versions, hubRelease{ID: 11, Tag: "v2", Name: "Second"})
	syncNow()
	if cfg.run.Merged != 1 || cfg.run.Received < 3 || cfg.run.Sent < 2 {
		t.Fatalf("bad counters: %+v", cfg.run)
	}
	merge := git(dir, "rev-parse", "main")
	if merge != git(hub, "rev-parse", "main") || git(dir, "show", "-s", "--format=%P", merge) != left+" "+right || git(dir, "rev-parse", "other") != right {
		t.Fatal("merge or fetch failed")
	}
	rows, _ := releases(dir)
	if len(rows) != 2 || len(rows[0].Assets) != 2 {
		t.Fatalf("releases: %+v", rows)
	}
	items, _ := tickets(dir)
	if len(items) != 3 || items[0].Title != "renamed on GitHub" || items[1].State != "closed" || len(items[0].Comments) != 2 {
		t.Fatalf("imports: %+v", items)
	}
	items[0].Title = "edited on NAS"
	saveTickets(dir, items)
	syncNow()
	syncNow()
	if len(ghIssues) != 2 || ghIssues[0].Title != "edited on NAS" || len(ghComments) != 2 || len(prs) != 1 || len(versions) != 2 {
		t.Fatal("replay or patch failed")
	}
	items[0].Title = "NAS"
	saveTickets(dir, items)
	ghIssues[0].Title = "remote"
	if e = g.syncProject(ctx, "1000", "Demo", dir, client, &cfg); e == nil || !strings.Contains(e.Error(), "同时修改") {
		t.Fatalf("metadata conflict: %v", e)
	}
	left, right = add(dir, "a", "different"), add(hub, "a", "conflict")
	git(hub, "branch", "-D", "other")
	git(hub, "tag", "-f", "v1", right)
	if e = g.syncProject(ctx, "1000", "Demo", dir, client, &cfg); e == nil || !strings.Contains(e.Error(), "3 个引用") {
		t.Fatalf("missing conflict: %v", e)
	}
	if cfg.run.Failed != 3 || len(cfg.run.Failures) != 3 || cfg.run.Failures[0].NAS != left || cfg.run.Failures[0].Hub != right {
		t.Fatalf("conflicts: %+v", cfg.run)
	}
	if git(dir, "rev-parse", "main") != left || git(hub, "rev-parse", "main") != right || git(dir, "rev-parse", "v1") != base || g.branchID(ctx, hub, "other") != "" {
		t.Fatal("overwrote a conflict")
	}
}
func TestSyncControl(t *testing.T) {
	g := New(t.TempDir())
	if g.gitBin == "" {
		t.Skip("system Git required")
	}
	root := filepath.Join(g.root, "1000")
	dir := filepath.Join(root, "Demo.git")
	if _, e := createRepository(root, "1000", command{Name: "Demo", Readme: true}); e != nil {
		t.Fatal(e)
	}
	g.syncRemote = func(slug, token string) *gitHubRemote {
		return &gitHubRemote{gitURL: filepath.Join(g.root, "missing-directory"), local: true}
	}
	send := func(origin, body string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", origin+link.Base+"/v1/sync", strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-FnGit-Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Trim-Userid", "1000")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != want || strings.Contains(w.Body.String(), "fixture-token") {
			t.Fatalf("sync response %d", w.Code)
		}
	}
	const payload = `{"Name":"Demo","Action":"enable","Repo":"test/demo","Token":"fixture-token","Confirm":true}`
	send("http://localhost", payload, 400)
	send("https://localhost", strings.Replace(payload, "test/demo", "https://localhost/x", 1), 400)
	send("https://localhost", payload, 200)
	for i := 0; i < 200 && syncSummary(dir).Status != "attention"; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, syncFile))
	if syncSummary(dir).Status != "attention" || strings.Contains(string(raw), "fixture-token") {
		t.Fatal("missing failure or token exposed")
	}
	if h := syncSummary(dir).History; len(h) != 1 || h[0].Trigger != "手动" || h[0].Status != "attention" {
		t.Fatalf("missing history: %+v", h)
	}
	send("https://localhost", `{"Name":"Demo","Action":"pause","Confirm":true}`, 200)
	send("https://localhost", `{"Name":"Demo","Action":"scope","SkipTickets":true,"SkipReleases":true,"Confirm":true}`, 200)
	if v := syncSummary(dir); !v.SkipTickets || !v.SkipReleases {
		t.Fatal("scope not saved")
	}
	paused, _ := loadSync(dir)
	if paused.Enabled || !paused.Paused || paused.Sealed == "" || syncSummary(dir).Next != 0 {
		t.Fatal("pause did not retain credentials or stop scheduling")
	}
	send("https://localhost", `{"Name":"Demo","Action":"now"}`, 409)
	send("https://localhost", `{"Name":"Demo","Action":"resume"}`, 200)
	for i := 0; i < 250 && len(syncSummary(dir).History) < 2; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if v := syncSummary(dir); len(v.History) != 2 || v.Paused || !v.Enabled || v.Next != v.Started+300 {
		t.Fatalf("bad resume: %+v", v)
	}
	send("https://localhost", `{"Name":"Demo","Action":"disable","Confirm":true}`, 200)
	c, _ := loadSync(dir)
	if c.Enabled || c.Sealed != "" {
		t.Fatal("credential retained")
	}
}

func TestLFSCloudFixture(t *testing.T) {
	g := New(t.TempDir())
	if g.gitBin == "" {
		t.Skip("native Git required")
	}
	ctx := context.Background()
	dir, work := t.TempDir(), t.TempDir()
	payload := "LFS data for upload and download"
	item, e := saveBlob(dir, "lfs", strings.NewReader(payload), "", -1)
	if e != nil {
		t.Fatal(e)
	}
	git := func(in string, args ...string) string {
		t.Helper()
		out, err := g.gitRun(ctx, work, nil, in, args...)
		if err != nil {
			t.Fatalf("%v %v", args, err)
		}
		return out
	}
	git("", "init", "--bare")
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", item.SHA256, item.Size)
	id := git(pointer, "hash-object", "-w", "--stdin")
	tr := git("100644 blob "+id+"\tlarge.bin\n", "mktree")
	tip := git("test", "commit-tree", tr)
	calls := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls <- req.URL.Path
		switch req.URL.Path {
		case "/info/lfs/objects/batch":
			username, tok, ok := req.BasicAuth()
			if !ok || username != "x-access-token" || tok != "fake" {
				t.Error("batch requires auth")
			}
			var input struct {
				Operation string
				Objects   []lfsObject
			}
			if json.NewDecoder(req.Body).Decode(&input) != nil || len(input.Objects) != 1 || input.Objects[0].OID != item.SHA256 {
				t.Error("invalid batch")
				w.WriteHeader(400)
				return
			}
			fmt.Fprintf(w, `{"objects":[{"oid":"%s","size":%d,"actions":{"%s":{"href":"http://%s/info/lfs/store"},"verify":{"href":"http://%s/info/lfs/verify"}}}]}`, item.SHA256, item.Size, input.Operation, req.Host, req.Host)
		case "/info/lfs/store":
			if req.Header.Get("Authorization") != "" {
				t.Error("credential forwarded")
			}
			if req.Method == "PUT" {
				b, _ := io.ReadAll(req.Body)
				if string(b) != payload {
					t.Error("wrong content")
				}
			} else {
				io.WriteString(w, payload)
			}
		case "/info/lfs/verify":
			if req.Method != "POST" {
				t.Error("expected verify")
			}
		default:
			t.Error("unexpected path")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	remote := newGitHub("fake/demo", "fake")
	remote.gitURL = server.URL
	remote.local = true
	if e = g.syncLargeFiles(ctx, remote, dir, work, tip, "", ""); e != nil {
		t.Fatal(e)
	}
	dst := t.TempDir()
	if e = g.syncLargeFiles(ctx, remote, dst, work, tip, "", tip); e != nil {
		t.Fatal(e)
	}
	got, err := os.ReadFile(blobName(dst, "lfs", item.SHA256))
	if err != nil || string(got) != payload || len(calls) != 5 {
		t.Fatalf("invalid round trip: %v, %d calls", err, len(calls))
	}
}
