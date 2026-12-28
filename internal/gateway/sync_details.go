package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// GitHub identities and milestones are repository metadata. They do not
// grant access to a NAS account or satisfy local review requirements.
type classification struct {
	Labels, Assignees []string
	Milestone         int
	MilestoneTitle    string
}
type hubLabel struct{ Name string }
type hubMilestone struct {
	Number int
	Title  string
}
type hubReview struct {
	ID          int64
	User        hubUser
	State, Body string
	Commit      string     `json:"commit_id"`
	Submitted   *time.Time `json:"submitted_at"`
}
type issueConflict struct {
	Number, Remote                       int
	Field, Local, Hub                    string
	RemoteTitle, RemoteBody, RemoteState string
	Details                              *classification
}

var loginName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}$")

func classify(labels, people []string, milestone int) (*classification, error) {
	if len(labels) > 100 || len(people) > 10 || milestone < 0 || milestone > 2147483647 {
		return nil, errors.New("标签、负责人或里程碑超出限制")
	}
	result := &classification{Labels: []string{}, Assignees: []string{}, Milestone: milestone}
	for i, items := range [][]string{labels, people} {
		names := map[string]bool{}
		for _, v := range items {
			v = strings.TrimSpace(v)
			if i == 1 {
				v = strings.TrimPrefix(v, "@")
			}
			if v == "" || strings.ContainsAny(v, "\r\n\x00") || utf8.RuneCountInString(v) > 100 || i == 1 && !loginName.MatchString(v) {
				return nil, errors.New("请检查标签和 GitHub 用户名")
			}
			k := strings.ToLower(v)
			if names[k] {
				continue
			}
			names[k] = true
			if i == 0 {
				result.Labels = append(result.Labels, v)
			} else {
				result.Assignees = append(result.Assignees, v)
			}
		}
	}
	slices.Sort(result.Labels)
	slices.Sort(result.Assignees)
	return result, nil
}
func (v hubIssue) tags() (*classification, error) {
	var labels, people []string
	for _, l := range v.Labels {
		labels = append(labels, l.Name)
	}
	for _, p := range v.Assignees {
		people = append(people, p.Login)
	}
	a, e := classify(labels, people, v.Milestone.Number)
	if e == nil {
		a.MilestoneTitle = v.Milestone.Title
	}
	return a, e
}
func (a *classification) key() string {
	if a == nil {
		return ""
	}
	copy := *a
	copy.MilestoneTitle = ""
	b, _ := json.Marshal(copy)
	return fingerprint(string(b))
}
func (c *syncConfig) conflict(issue issueConflict) {
	if len(c.Conflicts) < 50 && len(issue.RemoteBody) <= 65536 {
		c.Conflicts = append(c.Conflicts, issue)
	}
}
func syncClassification(ctx context.Context, r *gitHubRemote, c *syncConfig, t *ticket, v hubIssue) error {
	if c.Metadata == nil {
		c.Metadata = map[int]string{}
	}
	hub, e := v.tags()
	if e != nil {
		return e
	}
	local := t.Details
	left, right, old := local.key(), hub.key(), c.Metadata[t.Remote]
	empty, _ := classify(nil, nil, 0)
	switch {
	case local == nil || left == right || left == old:
		t.Details = hub
		c.Metadata[t.Remote] = right
	case old == right || old == "" && right == empty.key():
		var ms any
		if local.Milestone > 0 {
			ms = local.Milestone
		}
		fields := map[string]any{"labels": local.Labels, "assignees": local.Assignees, "milestone": ms}
		var got hubIssue
		if err := r.request(ctx, "PATCH", fmt.Sprintf("issues/%d", t.Remote), fields, &got); err != nil {
			return err
		}
		received, err := got.tags()
		if err != nil || got.Number != t.Remote || received.key() != left {
			return fmt.Errorf("#%d GitHub 未接受全部分类，请检查标签、负责人、里程碑编号和权限", t.Number)
		}
		t.Details = received
		c.Metadata[t.Remote] = left
	default:
		c.conflict(issueConflict{Number: t.Number, Remote: t.Remote, Field: "metadata", Local: left, Hub: right, Details: hub})
		return fmt.Errorf("#%d 分类信息两端同时修改", t.Number)
	}
	return nil
}

// A NAS reviewer is not the token holder. Publish only a COMMENT with
// provenance, never an APPROVE or a REQUEST_CHANGES under another identity.
func (g *Gateway) syncReviews(ctx context.Context, dir string, r *gitHubRemote, c *syncConfig, t *ticket) error {
	path := fmt.Sprintf("pulls/%d/reviews", t.Remote)
	rows, err := pages[hubReview](ctx, r, path)
	if err != nil {
		return err
	}
	reviews := []hubReview{}
	for _, row := range rows {
		if row.ID <= 0 || row.State == "PENDING" || row.Submitted == nil {
			continue
		}
		reviews = append(reviews, row)
	}
	t.HubReviews = reviews
	a := t.Review
	if a == nil || t.ExternalHead || t.State != "open" || a.Sent > 0 || !t.approved(dir, g.branchID(ctx, dir, t.Base), g.branchID(ctx, dir, t.Head)) {
		return nil
	}
	marker := fmt.Sprintf("\n\n<!-- fngit-review:%s:%d:%s:%d -->", c.Marker, t.Number, a.HeadID, a.At)
	for _, row := range reviews {
		if row.Commit == a.HeadID && strings.HasSuffix(row.Body, marker) {
			a.Sent = row.ID
			return nil
		}
	}
	body := "FnGit Link · NAS " + a.UID + " 已在飞牛审批提交 " + a.HeadID
	if a.Note != "" {
		body += "\n\n" + a.Note
	}
	var got hubReview
	if err := r.request(ctx, "POST", path, map[string]string{"body": body + marker, "event": "COMMENT", "commit_id": a.HeadID}, &got); err != nil {
		return err
	}
	if got.ID <= 0 {
		return errors.New("GitHub 未返回审阅编号")
	}
	a.Sent = got.ID
	return nil
}

// Resolve only a conflict the owner has seen. A later remote change is
// detected by comparing the baseline again during the next normal sync.
func resolveIssue(dir string, c *syncConfig, number int, field, local, hub, choice string) error {
	if !c.Paused || c.Enabled || choice != "local" && choice != "remote" {
		return errors.New("请先暂停同步并核对所选版本")
	}
	list, e := tickets(dir)
	if e != nil || number < 1 || number > len(list) {
		return errors.New("找不到议题")
	}
	t := &list[number-1]
	for i, row := range c.Conflicts {
		if row.Number != number || t.Remote != row.Remote || row.Field != field || row.Hub != hub || row.Local != local {
			continue
		}
		if field == "metadata" && row.Details != nil && t.Details.key() == local {
			if choice == "remote" {
				t.Details = row.Details
			}
			if c.Metadata == nil {
				c.Metadata = map[int]string{}
			}
			c.Metadata[row.Remote] = hub
		} else if field == "text" && fingerprint(t.Title, t.Body, t.State) == local && t.State != "merged" && row.RemoteState != "merged" {
			if choice == "remote" {
				t.Title = row.RemoteTitle
				t.Body = row.RemoteBody
				t.State = row.RemoteState
				t.Review = nil
			}
			c.Issues[row.Remote] = hub
		} else {
			break
		}
		t.Updated = time.Now().Unix()
		if e = saveTickets(dir, list); e != nil {
			return e
		}
		c.Conflicts = slices.Delete(c.Conflicts, i, i+1)
		return nil
	}
	return errors.New("记录已变化或涉及合并状态，请重新同步并核对")
}
