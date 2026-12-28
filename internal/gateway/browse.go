package gateway

import (
	"bytes"
	"context"
	"fngitlink/internal/link"
	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type item struct {
	Name, Kind string
	Change     *revision
}

// Walk the first-parent tree once per revision, not once per file. Avoid
// opening blobs or shelling out to Git for a potentially large listing.
func latestChanges(ctx context.Context, head *object.Commit, dir string, tree *object.Tree, rows []item) {
	if len(rows) == 0 || len(rows) > 2048 {
		return
	}
	pending := len(rows)
	cur := head
	deadline := time.Now().Add(350 * time.Millisecond)
	for depth := 0; depth < 48 && pending > 0 && ctx.Err() == nil && time.Now().Before(deadline); depth++ {
		change := summary(cur)
		var parent *object.Commit
		var prev *object.Tree
		var err error
		if cur.NumParents() > 0 {
			parent, err = cur.Parent(0)
			if err != nil {
				return
			}
			prev, err = parent.Tree()
			if err != nil {
				return
			}
			if dir != "" {
				prev, err = prev.Tree(dir)
				if err != nil && err != object.ErrDirectoryNotFound {
					return
				}
			}
		}
		old := map[string]object.TreeEntry{}
		if prev != nil {
			if len(prev.Entries) > 8192 {
				return
			}
			for _, f := range prev.Entries {
				old[f.Name] = f
			}
		}
		for i, f := range tree.Entries {
			if rows[i].Change != nil {
				continue
			}
			p, found := old[f.Name]
			if !found || p.Hash != f.Hash || p.Mode != f.Mode {
				rows[i].Change = &change
				pending--
			}
		}
		if parent == nil {
			break
		}
		cur = parent
	}
}

type revision struct {
	Hash, Subject, Author string
	Time                  int64
}
type content struct {
	Text, Note string
	Size       int64
}
type diffItem struct{ Name, Status, Patch string }

func subject(s string) string {
	first, _, _ := strings.Cut(s, "\n")
	if len(first) > 400 {
		first = first[:400] + "…"
	}
	return first
}
func summary(c *object.Commit) revision {
	return revision{c.Hash.String(), subject(c.Message), c.Author.Name, c.Committer.When.Unix()}
}
func preview(t *object.Tree, path string) content {
	size, e := t.Size(path)
	if e != nil {
		return content{Note: "无法读取文件"}
	}
	if size > 512<<10 {
		return content{Size: size, Note: "文件超过 512 KiB，请克隆后查看。"}
	}
	f, e := t.File(path)
	if e != nil {
		return content{Note: "无法读取文件"}
	}
	r, e := f.Reader()
	if e != nil {
		return content{Note: "文件读取失败"}
	}
	defer r.Close()
	data, e := io.ReadAll(io.LimitReader(r, (512<<10)+1))
	if e != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return content{Note: "二进制或非 UTF-8 文件，请克隆后查看。", Size: size}
	}
	if bytes.Count(data, []byte("\n")) > 8000 {
		return content{Note: "超过 8000 行，请克隆后查看。", Size: size}
	}
	return content{Size: size, Text: string(data)}
}
func (g *Gateway) readRepository(w http.ResponseWriter, r *http.Request, root, uid string) {
	q := r.URL.Query()
	name, ref, path, view := q.Get("name"), q.Get("ref"), q.Get("path"), q.Get("view")
	if !link.ValidName(name) || len(path) > 2048 || (path != "" && (!fs.ValidPath(path) || path == ".")) {
		problem(w, 400, "路径无效")
		return
	}
	dir := filepath.Join(root, name+".git")
	owner := scope(r, uid)
	role := roleFor(dir, owner, uid)
	if role == "" {
		problem(w, 404, "未找到仓库")
		return
	}
	m, e := readInfo(dir)
	if role != "owner" {
		m.Starred = false
	}
	if e != nil || m.State == "trash" {
		problem(w, 404, "未找到仓库")
		return
	}
	repo, e := git.PlainOpen(dir)
	if e != nil {
		problem(w, 500, "打开仓库失败")
		return
	}
	defer repo.Close()
	it, e := repo.Branches()
	if e != nil {
		problem(w, 500, "无法读取分支")
		return
	}
	branches := []string{}
	e = it.ForEach(func(b *plumbing.Reference) error { branches = append(branches, b.Name().Short()); return nil })
	if e != nil {
		problem(w, 500, "分支读取失败")
		return
	}
	sort.Strings(branches)
	out := map[string]any{"uid": uid, "owner": owner, "role": role, "repo": m, "branches": branches, "backend": g.GitBackend()}
	if (view == "" || view == "tree") && path == "" {
		if tags, err := repo.Tags(); err == nil {
			n := 0
			for n < 4096 {
				if _, err := tags.Next(); err != nil {
					break
				}
				n++
			}
			tags.Close()
			out["tagCount"] = n
		}
	}
	if view == "conflicts" {
		if role != "owner" {
			problem(w, 403, "仅限所有者")
			return
		}
		cfg, err := loadSync(dir)
		if err != nil {
			problem(w, 500, "同步配置不可用")
			return
		}
		out["sync"] = syncSummary(dir)
		rows, _ := tickets(dir)
		items := []map[string]any{}
		for _, c := range cfg.Conflicts {
			if c.Number <= 0 || c.Number > len(rows) {
				continue
			}
			t := rows[c.Number-1]
			items = append(items, map[string]any{"conflict": c, "title": t.Title, "body": t.Body, "state": t.State, "details": t.Details})
		}
		out["items"] = items
		out["counts"] = countsFor(rows)
		jsonReply(w, out)
		return
	}
	if view == "settings" && role == "owner" {
		list, err := members(dir)
		if err != nil {
			problem(w, 500, "权限读取失败")
			return
		}
		out["members"] = list
		out["sync"] = syncSummary(dir)
	}
	if view == "issues" || view == "pulls" || view == "ticket" {
		g.showTickets(w, r, dir, view, out)
		return
	}
	if view == "tree" || view == "" || view == "settings" || view == "branches" || view == "releases" {
		if role == "owner" {
			out["sync"] = syncSummary(dir)
		}
		out["counts"] = ticketCounts(dir)
	}
	if view == "sidebar" || view == "releases" {
		g.repositorySidebar(w, r.Context(), dir, repo, m, branches, view, out)
		return
	}
	if len(branches) == 0 {
		jsonReply(w, out)
		return
	}
	if ref == "" {
		ref = m.Default
		if _, e = repo.Reference(plumbing.NewBranchReferenceName(ref), false); e != nil {
			ref = branches[0]
		}
	}
	if !branchOK(ref) {
		problem(w, 400, "分支名无效")
		return
	}
	b, e := repo.Reference(plumbing.NewBranchReferenceName(ref), true)
	if e != nil {
		problem(w, 404, "分支不存在")
		return
	}
	out["ref"] = ref
	c, e := repo.CommitObject(b.Hash())
	if e != nil {
		problem(w, 500, "无法读取提交")
		return
	}
	if view == "history" {
		rows := []revision{}
		log, e := repo.Log(&git.LogOptions{From: c.Hash})
		if e != nil {
			problem(w, 500, "无法读取历史")
			return
		}
		defer log.Close()
		for len(rows) < 100 {
			next, err := log.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				problem(w, 500, "历史读取失败")
				return
			}
			rows = append(rows, summary(next))
		}
		out["history"] = rows
		jsonReply(w, out)
		return
	}
	if sha := q.Get("sha"); sha != "" {
		if len(sha) != len(c.Hash.String()) || plumbing.NewHash(sha).String() != sha {
			problem(w, 400, "提交号无效")
			return
		}
		c, e = repo.CommitObject(plumbing.NewHash(sha))
		if e != nil {
			problem(w, 404, "未找到提交")
			return
		}
	}
	out["commit"] = summary(c)
	tree, e := c.Tree()
	if e != nil {
		problem(w, 500, "读取目录失败")
		return
	}
	if view == "diff" {
		var before *object.Tree
		if c.NumParents() > 0 {
			parent, err := c.Parent(0)
			if err != nil {
				problem(w, 500, "父提交不可用")
				return
			}
			before, e = parent.Tree()
			if e != nil {
				problem(w, 500, "父目录不可用")
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		changes, e := object.DiffTreeContext(ctx, before, tree)
		if e != nil {
			problem(w, 422, "请在本地查看此提交")
			return
		}
		rows := []diffItem{}
		total := 0
		for _, ch := range changes {
			if len(rows) == 100 {
				out["limited"] = true
				break
			}
			name, status := ch.To.Name, "修改"
			if ch.From.Name == "" {
				status = "新增"
			} else if name == "" {
				name = ch.From.Name
				status = "删除"
			}
			entry := diffItem{Name: name, Status: status}
			valid := true
			for _, f := range []object.ChangeEntry{ch.From, ch.To} {
				if f.Name == "" {
					continue
				}
				if !f.TreeEntry.Mode.IsFile() {
					valid = false
					break
				}
				size, e := repo.Storer.EncodedObjectSize(f.TreeEntry.Hash)
				if e != nil || size > 64<<10 {
					valid = false
					break
				}
			}
			if valid && total < 512<<10 && ctx.Err() == nil {
				if p, e := ch.PatchContext(ctx); e == nil {
					entry.Patch = p.String()
					total += len(entry.Patch)
				}
			}
			rows = append(rows, entry)
		}
		out["changes"] = rows
		jsonReply(w, out)
		return
	}
	if view == "find" {
		files := object.NewTreeWalker(tree, true, nil)
		deadline := time.Now().Add(2 * time.Second)
		defer files.Close()
		names := []string{}
		size := 0
		for r.Context().Err() == nil {
			if time.Now().After(deadline) {
				out["limited"] = true
				break
			}
			name, entry, err := files.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				problem(w, 500, "无法读取文件索引")
				return
			}
			if entry.Mode == filemode.Dir || entry.Mode == filemode.Submodule {
				continue
			}
			size += len(name)
			if len(names) >= 20000 || size > 2<<20 {
				out["limited"] = true
				break
			}
			names = append(names, name)
		}
		out["paths"] = names
		jsonReply(w, out)
		return
	}
	if view == "file" {
		if path == "" {
			problem(w, 400, "文件路径为空")
			return
		}
		entry, err := tree.FindEntry(path)
		if err != nil || entry.Mode == filemode.Dir {
			problem(w, 404, "文件不存在")
			return
		}
		out["file"] = preview(tree, path)
		jsonReply(w, out)
		return
	}
	if path != "" {
		tree, e = tree.Tree(path)
		if e != nil {
			problem(w, 404, "未找到目录")
			return
		}
	}
	entries := []item{}
	for _, f := range tree.Entries {
		kind := "file"
		if f.Mode == filemode.Dir {
			kind = "dir"
		} else if f.Mode == filemode.Submodule {
			kind = "submodule"
		}
		entries = append(entries, item{Name: f.Name, Kind: kind})
		if strings.EqualFold(f.Name, "README.md") && kind == "file" {
			out["readme"] = preview(tree, f.Name)
		}
	}
	latestChanges(r.Context(), c, path, tree, entries)
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if (a.Kind == "dir") != (b.Kind == "dir") {
			return a.Kind == "dir"
		}
		return a.Name < b.Name
	})
	out["entries"] = entries
	jsonReply(w, out)
}
