package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type comment struct {
	Author, Body string
	Created      int64
	Remote       int64
}
type ticket struct {
	Details                          *classification
	HubReviews                       []hubReview
	Number                           int
	Kind, Title, Body, Author, State string
	Base, Head, MergeID              string
	Created, Updated                 int64
	Comments                         []comment
	Remote                           int
	ExternalHead                     bool
	Review                           *approval
}

type approval struct {
	Note                string
	Sent                int64
	UID, BaseID, HeadID string
	At                  int64
}

func (t ticket) approved(dir, base, head string) bool {
	a := t.Review
	if a == nil || a.BaseID != base || a.HeadID != head || base == "" || head == "" || a.UID == "" || t.Author == "NAS "+a.UID {
		return false
	}
	return canPush(roleFor(dir, filepath.Base(filepath.Dir(dir)), a.UID))
}

const ticketFile = "fngit-tickets.json"

func tickets(dir string) ([]ticket, error) {
	list := []ticket{}
	e := readJSON(dir, ticketFile, &list)
	return list, e
}
func saveTickets(dir string, list []ticket) error {
	raw, e := json.Marshal(list)
	if e != nil || len(raw) > 60<<20 || len(list) > 5000 {
		return errors.New("议题存储已达到上限")
	}
	return saveJSON(dir, ticketFile, list)
}
func ticketCounts(dir string) map[string]int {
	list, _ := tickets(dir)
	return countsFor(list)
}
func countsFor(list []ticket) map[string]int {
	n := map[string]int{"issues": 0, "pulls": 0}
	for _, it := range list {
		if it.State == "open" {
			n[it.Kind]++
		}
	}
	return n
}
func (g *Gateway) showTickets(w http.ResponseWriter, r *http.Request, dir, view string, out map[string]any) {
	list, e := tickets(dir)
	if e != nil {
		problem(w, 500, "议题记录读取失败")
		return
	}
	out["counts"] = countsFor(list)
	if view != "ticket" {
		items := []map[string]any{}
		for i := len(list) - 1; i >= 0; i-- {
			t := list[i]
			if t.Kind != view {
				continue
			}
			items = append(items, map[string]any{"Number": t.Number, "Title": t.Title, "Author": t.Author, "State": t.State, "Updated": t.Updated, "Comments": len(t.Comments), "Head": t.Head, "Base": t.Base, "Remote": t.Remote, "Details": t.Details})
		}
		out["items"] = items
		jsonReply(w, out)
		return
	}
	n, err := strconv.Atoi(r.URL.Query().Get("number"))
	if err != nil || n <= 0 || n > len(list) {
		problem(w, 404, "找不到该议题或合并请求")
		return
	}
	t := list[n-1]
	out["ticket"] = t
	if t.Kind == "pulls" && !t.ExternalHead {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		a, b := g.branchID(ctx, dir, t.Base), g.branchID(ctx, dir, t.Head)
		out["baseID"] = a
		out["headID"] = b
		out["approved"] = t.approved(dir, a, b)
		if a != "" && b != "" && t.State != "merged" {
			d, e := g.gitLocal(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--no-color", a+"..."+b, "--")
			if e != nil {
				out["diffNote"] = "无法生成差异或超过 2 MiB，请在本地核对。"
			} else {
				out["patch"] = d
			}
		}
	}
	jsonReply(w, out)
}
func (g *Gateway) updateTicket(w http.ResponseWriter, parent context.Context, dir, uid, role string, m repoInfo, c command) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	list, e := tickets(dir)
	if e != nil {
		problem(w, 500, "议题记录读取失败")
		return
	}
	c.Title = strings.TrimSpace(c.Title)
	c.Body = strings.TrimSpace(c.Body)
	if utf8.RuneCountInString(c.Title) > 180 || utf8.RuneCountInString(c.Body) > 16000 || strings.ContainsAny(c.Title, "\r\n\x00") {
		problem(w, 400, "请检查标题和正文长度")
		return
	}
	now := time.Now().Unix()
	if c.Action == "ticket" {
		if c.Title == "" || (c.Kind != "issues" && c.Kind != "pulls") {
			problem(w, 400, "请填写标题和类型")
			return
		}
		if c.Kind == "pulls" {
			if c.Base == c.Head || g.branchID(ctx, dir, c.Head) == "" || g.branchID(ctx, dir, c.Base) == "" {
				problem(w, 400, "请指定两个现有的不同分支，需要系统 Git")
				return
			}
			for _, t := range list {
				if t.Kind == "pulls" && t.State == "open" && t.Base == c.Base && t.Head == c.Head {
					problem(w, 409, "这两个分支已有未合并的请求")
					return
				}
			}
		} else {
			c.Base = ""
			c.Head = ""
		}
		c.Number = len(list) + 1
		list = append(list, ticket{Number: c.Number, Kind: c.Kind, Title: c.Title, Body: c.Body, Author: "NAS " + uid, State: "open", Base: c.Base, Head: c.Head, Created: now, Updated: now})
	}
	if c.Number <= 0 || c.Number > len(list) {
		problem(w, 404, "未找到记录")
		return
	}
	t := &list[c.Number-1]
	if role == "discuss" && c.Action != "comment" && (t.Author != "NAS "+uid || t.Kind != "issues") {
		problem(w, 403, "讨论权限只能管理本人创建的 Issue")
		return
	}
	switch c.Action {
	case "ticket":
	case "classify":
		if !canPush(role) {
			problem(w, 403, "仅有写权限的成员可修改分类")
			return
		}
		details, err := classify(c.Labels, c.Assignees, c.Milestone)
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		if t.Details != nil && t.Details.Milestone == details.Milestone {
			details.MilestoneTitle = t.Details.MilestoneTitle
		}
		t.Details = details
	case "comment":
		if c.Body == "" {
			problem(w, 400, "请填写评论")
			return
		}
		t.Comments = append(t.Comments, comment{Author: "NAS " + uid, Body: c.Body, Created: now})
	case "editTicket":
		if c.Title == "" {
			problem(w, 400, "请填写标题")
			return
		}
		t.Title = c.Title
		t.Body = c.Body
	case "state":
		if t.State == "merged" || (c.State != "closed" && c.State != "open") {
			problem(w, 409, "当前状态不允许此操作")
			return
		}
		t.Review = nil
		t.State = c.State
	case "approve", "merge":
		if t.Kind != "pulls" || t.State != "open" || t.ExternalHead {
			problem(w, 409, "当前请求无法直接合并")
			return
		}
		a, b := g.branchID(ctx, dir, t.Base), g.branchID(ctx, dir, t.Head)
		if a == "" || b == "" || a != c.BaseID || b != c.HeadID {
			problem(w, 409, "源分支或目标分支已变化，请刷新后重新审阅")
			return
		}
		if c.Action == "approve" {
			if !canPush(role) || t.Author == "NAS "+uid {
				problem(w, 403, "需要其他有写权限的成员审批")
				return
			}
			t.Review = &approval{Note: c.Body, UID: uid, BaseID: a, HeadID: b, At: now}
			break
		}
		if m.Protected && m.Default == t.Base && !t.approved(dir, a, b) {
			problem(w, 409, "默认分支受保护，需要其他读写成员审批当前提交")
			return
		}
		id, e := g.mergeObjects(ctx, dir, a, b, fmt.Sprintf("Merge #%d: %s\n\nReviewed by NAS %s", t.Number, t.Title, uid))
		if e != nil {
			problem(w, 409, e.Error())
			return
		}
		if _, e := g.gitLocal(ctx, dir, "update-ref", "refs/heads/"+t.Base, id, a); e != nil {
			problem(w, 409, "分支已变化，未更新")
			return
		}
		t.State = "merged"
		t.MergeID = id
	default:
		problem(w, 400, "未知操作")
		return
	}
	t.Updated = now
	if saveTickets(dir, list) != nil {
		problem(w, 500, "记录保存失败，请核对仓库状态后重试")
		return
	}
	jsonReply(w, map[string]any{"Number": t.Number, "Name": strings.TrimSuffix(filepath.Base(dir), ".git"), "State": t.State, "MergeID": t.MergeID})
}
