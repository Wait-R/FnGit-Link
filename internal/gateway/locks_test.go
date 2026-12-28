package gateway

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type queuedResponse struct {
	*httptest.ResponseRecorder
	first   sync.Once
	writing chan struct{}
	release chan struct{}
}

func (w *queuedResponse) Write(b []byte) (int, error) {
	w.first.Do(func() { close(w.writing); <-w.release })
	return w.ResponseRecorder.Write(b)
}

// Reproduce the 0.3.0 account-wide stall by holding a Git response open.
// No real NAS, users, credentials or live API endpoints are involved.
func TestLANScheduling(t *testing.T) {
	g := NewEmbedded(t.TempDir())
	for _, uid := range []string{"1000", "1001"} {
		for _, name := range []string{"Alpha", "Beta"} {
			_, err := createRepository(filepath.Join(g.root, uid), uid, command{Name: name, Readme: true, Default: "main"})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	w := &queuedResponse{ResponseRecorder: httptest.NewRecorder(), writing: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	finish := func() { once.Do(func() { close(w.release) }) }
	defer finish()
	ref := "/git/1000/Alpha.git/info/refs"
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.repo(w, httptest.NewRequest("GET", ref+"?service=git-upload-pack", nil), "1000", ref)
	}()
	select {
	case <-w.writing:
	case <-time.After(2 * time.Second):
		t.Fatal("no stream")
	}
	results := make(chan string, 6)
	web := func(uid, name string) {
		r := httptest.NewRecorder()
		g.workspace(r, httptest.NewRequest("GET", "/v1/repository?name=Beta", nil), uid, "/v1/repository")
		if r.Code != 200 {
			t.Errorf("%s web failure %d", uid, r.Code)
		}
		results <- name
	}
	go web("1000", "same-uid-other-repo")
	go web("1001", "other-uid")
	go func() {
		_, e := g.profileID("1000")
		if e != nil {
			t.Error(e)
		}
		results <- "forward-list-profile"
	}()
	go func() {
		rr := httptest.NewRecorder()
		path := "/git/1000/Beta.git/info/refs"
		g.repo(rr, httptest.NewRequest("GET", path+"?service=git-upload-pack", nil), "1000", path)
		if rr.Code != 200 {
			t.Error("ref failure")
		}
		results <- "git-refs-other-repo"
	}()

	go func() {
		rr := httptest.NewRecorder()
		g.workspace(rr, httptest.NewRequest("GET", "/v1/repositories", nil), "1000", "/v1/repositories")
		if rr.Code != 200 {
			t.Error("catalog failed")
		}
		results <- "catalog"
	}()
	go func() { release := g.lockRepo("1000", "ALPHA", false); release(); results <- "parallel reader" }()
	for range 6 {
		select {
		case key := <-results:
			t.Log("completed while Alpha still open:", key)
		case <-time.After(2 * time.Second):
			t.Fatal("head-of-line blocking")
		}
	}
	writer := make(chan struct{})
	go func() { defer g.lockRepo("1000", "alpha", true)(); close(writer) }()
	select {
	case <-writer:
		t.Fatal("writer entered active repository")
	case <-time.After(40 * time.Millisecond):
	}
	finish()
	<-done
	select {
	case <-writer:
	case <-time.After(time.Second):
		t.Fatal("writer stalled")
	}
}
func TestDashboardDuringWrite(t *testing.T) {
	g := NewEmbedded(t.TempDir())
	for _, n := range []string{"Alpha", "Beta"} {
		if _, err := createRepository(filepath.Join(g.root, "1"), "1", command{Name: n, Readme: true}); err != nil {
			t.Fatal(err)
		}
	}
	release := g.lockRepo("1", "Alpha", true)
	defer release()
	out := make(chan string, 1)
	go func() {
		w := httptest.NewRecorder()
		g.listRepositories(w, filepath.Join(g.root, "1"), "1")
		out <- w.Body.String()
	}()
	select {
	case body := <-out:
		if strings.Count(body, "\"Busy\":true") != 1 || !strings.Contains(body, "Beta") {
			t.Fatal(body)
		}
	case <-time.After(time.Second):
		t.Fatal("catalog queued behind push")
	}
}
