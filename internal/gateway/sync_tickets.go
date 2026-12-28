package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type hubUser struct{ Login string }
type hubBranch struct {
	Ref  string
	Repo struct {
		FullName string `json:"full_name"`
	}
}
type hubIssue struct {
	Labels             []hubLabel
	Assignees          []hubUser
	Milestone          hubMilestone
	Number             int
	Title, Body, State string
	User               hubUser
	PullRequest        *struct{} `json:"pull_request"`
	Head, Base         hubBranch
	Created            time.Time  `json:"created_at"`
	Updated            time.Time  `json:"updated_at"`
	Merged             *time.Time `json:"merged_at"`
	MergeID            string     `json:"merge_commit_sha"`
}
type hubComment struct {
	ID      int64
	Body    string
	User    hubUser
	Issue   string    `json:"issue_url"`
	Created time.Time `json:"created_at"`
}

func (g *Gateway) syncTickets(ctx context.Context, uid, name, dir string, r *gitHubRemote, c *syncConfig) error {
	issues, e := pages[hubIssue](ctx, r, "issues?state=all")
	if e != nil {
		return e
	}
	pulls, e := pages[hubIssue](ctx, r, "pulls?state=all")
	if e != nil {
		return e
	}
	comments, e := pages[hubComment](ctx, r, "issues/comments")
	if e != nil {
		return e
	}
	defer g.locks.take("meta/"+dir, true, false)()
	list, e := tickets(dir)
	if e != nil {
		return errors.New("无法读取本地议题")
	}
	if c.Marker == "" {
		c.Marker = rand.Text()
		if saveJSON(dir, syncFile, c) != nil {
			return errors.New("无法记录同步标识")
		}
	}
	marker := func(n, idx int) string { return fmt.Sprintf("\n\n<!-- fngit:%s:%d:%d -->", c.Marker, n, idx) }
	checkpoint := func() error {
		if saveTickets(dir, list) != nil || saveJSON(dir, syncFile, c) != nil {
			return errors.New("无法保存同步映射，请检查应用存储")
		}
		return nil
	}
	mapped := map[int]int{}
	for i, t := range list {
		if t.Remote > 0 {
			mapped[t.Remote] = i
		}
	}
	sources := map[int]hubIssue{}
	kinds := map[int]string{}
	for _, v := range issues {
		if v.PullRequest == nil {
			sources[v.Number] = v
			kinds[v.Number] = "issues"
		}
	}
	for _, v := range pulls {
		sources[v.Number] = v
		kinds[v.Number] = "pulls"
	}
	nums := make([]int, 0, len(sources))
	for n := range sources {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	var warnings []string
	c.Conflicts = nil
	for _, n := range nums {
		v := sources[n]
		kind := kinds[n]
		if n <= 0 || v.Title == "" || (v.State != "open" && v.State != "closed") {
			return errors.New("GitHub 议题数据异常")
		}
		if v.Merged != nil {
			v.State = "merged"
		}
		i, ok := mapped[n]
		if !ok {
			for j, t := range list {
				if t.Remote == 0 && kind == t.Kind && strings.HasSuffix(v.Body, marker(t.Number, 0)) {
					i = j
					// 已创建但未收到响应。还原创建时的 open 基线，让本地已关闭的记录补发关闭操作。
					if t.Title == v.Title && t.Body == strings.TrimSuffix(v.Body, marker(t.Number, 0)) {
						c.Issues[n] = fingerprint(t.Title, t.Body, "open")
					}
					ok = true
					break
				}
			}
			if !ok {
				i = len(list)
				list = append(list, ticket{Number: i + 1, Title: v.Title, Kind: kind, Author: "@" + v.User.Login, Body: v.Body, State: v.State, Created: v.Created.Unix(), Updated: v.Updated.Unix()})
			}
			list[i].Remote = n
			mapped[n] = i
		}
		t := &list[i]
		if kind != t.Kind {
			return errors.New("议题映射类型发生变化，请核对仓库")
		}
		if kind == "pulls" {
			t.Base = v.Base.Ref
			t.Head = v.Head.Ref
			t.ExternalHead = !strings.EqualFold(v.Head.Repo.FullName, r.slug)
			if v.Merged != nil {
				t.MergeID = v.MergeID
			}
		}
		suffix := marker(t.Number, 0)
		body := strings.TrimSuffix(v.Body, suffix)
		left, right, old := fingerprint(t.Title, t.Body, t.State), fingerprint(v.Title, body, v.State), c.Issues[n]
		switch {
		case left == right:
			c.Issues[n] = right
		case old == left || old == "" && t.Title == v.Title && t.Body == body && t.State == "open":
			t.Title = v.Title
			t.Body = body
			t.State = v.State
			t.Updated = v.Updated.Unix()
			c.Issues[n] = right
		case old == right:
			if t.State == "merged" || v.State == "merged" && t.State != "merged" {
				warnings = append(warnings, fmt.Sprintf("PR #%d 请核对 GitHub 合并状态", t.Number))
				continue
			}
			updatedBody := t.Body
			if strings.HasSuffix(v.Body, suffix) {
				updatedBody += suffix
			}
			payload := map[string]string{"title": t.Title, "body": updatedBody}
			if v.State != t.State {
				payload["state"] = t.State
			}
			if e = r.request(ctx, "PATCH", kind+"/"+strconv.Itoa(n), payload, nil); e != nil {
				return e
			}
			c.Issues[n] = left
		default:
			c.conflict(issueConflict{Number: t.Number, Remote: n, Field: "text", Local: left, Hub: right, RemoteTitle: v.Title, RemoteBody: body, RemoteState: v.State})
			warnings = append(warnings, fmt.Sprintf("#%d 两端同时修改，请核对后统一内容", t.Number))
		}
	}
	for _, v := range comments {
		n, _ := strconv.Atoi(v.Issue[strings.LastIndex(v.Issue, "/")+1:])
		i, ok := mapped[n]
		if !ok || v.ID <= 0 {
			continue
		}
		t := &list[i]
		known := false
		for j := range t.Comments {
			cm := &t.Comments[j]
			m := marker(t.Number, j+1)
			if cm.Remote == v.ID || cm.Remote == 0 && strings.HasSuffix(v.Body, m) {
				cm.Remote = v.ID
				cm.Body = strings.TrimSuffix(v.Body, m)
				known = true
				break
			}
		}
		if !known {
			t.Comments = append(t.Comments, comment{Author: "@" + v.User.Login, Body: v.Body, Created: v.Created.Unix(), Remote: v.ID})
			t.Updated = max(t.Updated, v.Created.Unix())
		}
	}
	if err := checkpoint(); err != nil {
		return err
	}
	for i := range list {
		t := &list[i]
		if t.Remote != 0 {
			if _, ok := sources[t.Remote]; !ok {
				warnings = append(warnings, fmt.Sprintf("#%d 远端已不可见，保留本地记录", t.Number))
				continue
			}
		} else {
			payload := map[string]string{"title": t.Title, "body": t.Body + marker(t.Number, 0)}
			if t.Kind == "pulls" {
				if t.State == "merged" {
					warnings = append(warnings, fmt.Sprintf("PR #%d 在首次同步前已合并，无法在 GitHub 补建", t.Number))
					continue
				}
				payload["head"] = t.Head
				payload["base"] = t.Base
			}
			var v hubIssue
			if e = r.request(ctx, "POST", t.Kind, payload, &v); e != nil {
				return e
			}
			if v.Number <= 0 {
				return errors.New("GitHub 未返回议题编号")
			}
			t.Remote = v.Number
			sources[v.Number] = v
			c.Issues[v.Number] = fingerprint(t.Title, t.Body, "open")
			if e = checkpoint(); e != nil {
				return e
			}
			if t.State == "closed" {
				if e = r.request(ctx, "PATCH", t.Kind+"/"+strconv.Itoa(t.Remote), map[string]string{"state": "closed"}, nil); e != nil {
					return e
				}
				c.Issues[v.Number] = fingerprint(t.Title, t.Body, t.State)
			}
		}
		if c.Details {
			if e := syncClassification(ctx, r, c, t, sources[t.Remote]); e != nil {
				if hubInterrupted(e) {
					return e
				}
				warnings = append(warnings, e.Error())
			}
		}
		for j := range t.Comments {
			cm := &t.Comments[j]
			if cm.Remote != 0 {
				continue
			}
			var v hubComment
			if e = r.request(ctx, "POST", fmt.Sprintf("issues/%d/comments", t.Remote), map[string]string{"body": cm.Body + marker(t.Number, j+1)}, &v); e != nil {
				return e
			}
			if v.ID <= 0 {
				return errors.New("GitHub 未返回评论编号")
			}
			cm.Remote = v.ID
			if e = checkpoint(); e != nil {
				return e
			}
		}
	}
	if c.Reviews && len(list) > 0 {
		// Bound each polling cycle, rotating over PRs for large projects.
		start := c.ReviewCursor % len(list)
		for i, count := 0, 0; i < len(list) && count < 20; i++ {
			j := (start + i) % len(list)
			t := &list[j]
			c.ReviewCursor = (j + 1) % len(list)
			if _, ok := sources[t.Remote]; !ok || t.Kind != "pulls" {
				continue
			}
			count++
			if err := g.syncReviews(ctx, dir, r, c, t); err != nil {
				if hubInterrupted(err) {
					c.ReviewCursor = j
					return err
				}
				warnings = append(warnings, fmt.Sprintf("PR #%d 审阅同步失败，%s", t.Number, err))
			}
		}
	}
	if e = checkpoint(); e != nil {
		return e
	}
	if len(warnings) > 0 {
		return errors.New(strings.Join(warnings[:min(3, len(warnings))], "；"))
	}
	return nil
}
