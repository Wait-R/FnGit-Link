package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMetadataConflictAndReviews(t *testing.T) {
	ctx := context.Background()
	g := New(t.TempDir())
	root := filepath.Join(g.root, "1000")
	dir := filepath.Join(root, "Study.git")
	if _, e := createRepository(root, "1000", command{Name: "Study", Readme: true}); e != nil {
		t.Fatal(e)
	}
	if g.gitBin == "" {
		t.Skip("requires git")
	}
	head := g.branchID(ctx, dir, "main")
	if _, e := g.gitLocal(ctx, dir, "branch", "test", head); e != nil {
		t.Fatal(e)
	}
	c := &syncConfig{Marker: "fixture", Paused: true, Issues: map[int]string{}}
	entry := ticket{Number: 1, Remote: 10, Kind: "pulls", State: "open", Head: "test", Base: "main", Author: "NAS 1001"}
	issue := hubIssue{Number: 10, Labels: []hubLabel{{Name: "bug"}}, Milestone: hubMilestone{Number: 4, Title: "first"}, Assignees: []hubUser{{Login: "demo"}}}
	now := time.Now()
	reviews := []hubReview{{State: "APPROVED", ID: 17, Submitted: &now}, {State: "PENDING", ID: 18}}
	var writes, posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "PATCH /issues/10":
			var data struct {
				Labels, Assignees []string
				Milestone         int
			}
			if json.NewDecoder(req.Body).Decode(&data) != nil || strings.Join(data.Labels, ",") != "QA" || data.Milestone != 2 || strings.Join(data.Assignees, ",") != "ada" {
				t.Error("incorrect metadata payload")
				w.WriteHeader(400)
				return
			}
			writes++
			json.NewEncoder(w).Encode(hubIssue{Number: 10, Labels: []hubLabel{{Name: "QA"}}, Assignees: []hubUser{{Login: "ada"}}, Milestone: hubMilestone{Number: 2, Title: "second"}})
		case "GET /pulls/10/reviews":
			json.NewEncoder(w).Encode(reviews)
		case "POST /pulls/10/reviews":
			var data map[string]string
			if json.NewDecoder(req.Body).Decode(&data) != nil || data["event"] != "COMMENT" || data["commit_id"] != head || !strings.Contains(data["body"], "looks good") {
				t.Error("incorrect review event")
			}
			posts++
			row := hubReview{ID: 19, Body: data["body"], Commit: head, State: "COMMENTED", Submitted: &now}
			reviews = append(reviews, row)
			json.NewEncoder(w).Encode(row)
		default:
			t.Errorf("unexpected call %s", req.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	remote := newGitHub("test/demo", "fake")
	remote.api = srv.URL
	remote.local = true
	if err := syncClassification(ctx, remote, c, &entry, issue); err != nil || entry.Details.MilestoneTitle != "first" {
		t.Fatal(err)
	}
	entry.Details, _ = classify([]string{"QA", "QA"}, []string{"@ada"}, 2)
	if err := syncClassification(ctx, remote, c, &entry, issue); err != nil || entry.Details.MilestoneTitle != "second" || writes != 1 {
		t.Fatal(err)
	}
	entry.Details, _ = classify([]string{"team"}, nil, 0)
	if err := syncClassification(ctx, remote, c, &entry, issue); err == nil || len(c.Conflicts) != 1 || writes != 1 {
		t.Fatal("both sides changed")
	}
	if e := saveTickets(dir, []ticket{entry}); e != nil {
		t.Fatal(e)
	}
	row := c.Conflicts[0]
	if resolveIssue(dir, c, 1, "metadata", "bad", row.Hub, "remote") == nil {
		t.Fatal("stale choice accepted")
	}
	if err := resolveIssue(dir, c, 1, "metadata", row.Local, row.Hub, "remote"); err != nil {
		t.Fatal(err)
	}
	records, _ := tickets(dir)
	if len(c.Conflicts) != 0 || records[0].Details.Milestone != 4 {
		t.Fatal("remote choice lost")
	}
	if err := g.syncReviews(ctx, dir, remote, c, &entry); err != nil || len(entry.HubReviews) != 1 || entry.Review != nil {
		t.Fatal("foreign approval counted or private draft imported")
	}
	entry.Review = &approval{UID: "1000", HeadID: head, BaseID: head, At: 1, Note: "looks good"}
	if err := g.syncReviews(ctx, dir, remote, c, &entry); err != nil || entry.Review.Sent != 19 {
		t.Fatal(err)
	}
	entry.Review.Sent = 0
	if err := g.syncReviews(ctx, dir, remote, c, &entry); err != nil || posts != 1 {
		t.Fatal("duplicate review")
	}
}
