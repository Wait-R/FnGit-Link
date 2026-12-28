package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
)

func TestSidebarRelease(t *testing.T) {
	root := t.TempDir()
	g := NewEmbedded(root)
	for _, user := range []string{"1000", "1001"} {
		_, err := createRepository(filepath.Join(root, user), user, command{Name: "Sample", Readme: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(root, "1000", "Sample.git")
	repo, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatal(err)
	}
	tag := plumbing.NewTagReferenceName("test/v1")
	if err = repo.Storer.SetReference(plumbing.NewHashReference(tag, head.Hash())); err != nil {
		t.Fatal(err)
	}
	if err = repo.Close(); err != nil {
		t.Fatal(err)
	}
	get := func(uid, view string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/v1/repository?name=Sample&view="+view, nil)
		w := httptest.NewRecorder()
		g.workspace(w, r, uid, "/v1/repository")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	post := func(c command, expected int) {
		t.Helper()
		c.Name = "Sample"
		w := httptest.NewRecorder()
		changeRepository(w, filepath.Join(root, "1000"), c)
		if w.Code != expected {
			t.Fatalf("%s: %d, want %d: %s", c.Action, w.Code, expected, w.Body.String())
		}
	}
	check := func(uid string, count int) {
		t.Helper()
		var got struct {
			ReleaseCount int
			Latest       release
			Stats        statistics
			Repo         repoInfo
		}
		body := get(uid, "sidebar")
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(body, "@fngit.invalid") || got.Stats.Authors != 1 || got.ReleaseCount != count || len(got.Stats.Languages) != 0 {
			t.Fatal(body)
		}
		if count > 0 && (got.Latest.Title != "首个版本" || got.Latest.Commit != head.Hash().String() || got.Latest.Notes != "") {
			t.Fatal(body)
		}
	}
	check("1000", 0)
	before := get("1000", "releases")
	if !strings.Contains(before, "test/v1") {
		t.Fatal(before)
	}
	post(command{Action: "release", Tag: "unknown"}, 404)
	post(command{Action: "release", Tag: "../invalid"}, 400)
	post(command{Action: "release", Tag: "test/v1", Notes: strings.Repeat("文", 4001)}, 400)
	c := command{Action: "release", Tag: "test/v1", Title: "首个版本", Notes: "**release notes**"}
	post(c, 200)
	post(c, 409)
	check("1000", 1)
	check("1001", 0)
	if !strings.Contains(get("1000", "releases"), c.Notes) {
		t.Fatal("release notes missing")
	}
	post(command{Action: "star"}, 200)
	if !strings.Contains(get("1000", "sidebar"), "\"Starred\":true") || strings.Contains(get("1001", "sidebar"), "\"Starred\":true") {
		t.Fatal("favorite scope")
	}
	post(command{Action: "unstar"}, 200)
	post(command{Action: "archive"}, 200)
	post(c, 400)
	post(command{Action: "restore"}, 200)
	repo, err = git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Storer.RemoveReference(tag); err != nil {
		t.Fatal(err)
	}
	if err = repo.Close(); err != nil {
		t.Fatal(err)
	}
	g = NewEmbedded(root)
	check("1000", 1)
}

func TestLanguageDetection(t *testing.T) {
	for file, want := range map[string]string{
		"a.c": "C", "a.CPP": "C++", "test.tsx": "TypeScript", "go.mod": "", "source.py": "Python", "page.vue": "Vue", "archive.bin": "", "run.ps1": "PowerShell", "example.min.js": "", "dockerfile": "Dockerfile", "Makefile": "Makefile", "README.md": "",
	} {
		if got := languageFor(file); got != want {
			t.Errorf("%s => %s, want %s", file, got, want)
		}
	}
}
