package gateway

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fngitlink/internal/link"
	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	formatcfg "github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/object"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed workspace.js
var workspaceJS []byte

//go:embed workspace.css
var workspaceCSS []byte

type repoInfo struct {
	Name, Description, State, Default, ObjectFormat string
	Created                                         int64
	Starred, Protected                              bool
}
type card struct {
	Owner, Role string
	Shared      bool
	Busy        bool
	repoInfo
	Commit, Message, Author string
	Updated                 int64
}
type command struct {
	Labels, Assignees                                         []string
	Milestone                                                 int
	User, Role, Body, Head, Base, HeadID, BaseID, Kind, State string
	Number                                                    int
	Action, Name, Description, Default, Ref, Branch, Confirm  string
	Tag, Title, Notes, ObjectFormat                           string
	Readme, Ignore                                            bool
}

func writeInfo(dir string, m repoInfo) error {
	return saveJSON(dir, "fngit.json", m)
}
func saveJSON(dir, name string, m any) error {
	tmp, err := os.CreateTemp(dir, ".meta-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(m)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}
func readInfo(dir string) (m repoInfo, err error) {
	name := strings.TrimSuffix(filepath.Base(dir), ".git")
	stat, err := os.Lstat(dir)
	if err != nil || !stat.IsDir() || !link.ValidName(name) {
		return m, os.ErrNotExist
	}
	f, err := os.Open(filepath.Join(dir, "fngit.json"))
	if os.IsNotExist(err) && name == "probe" {
		if _, err = os.Stat(filepath.Join(dir, "HEAD")); err != nil {
			return m, err
		}
		return repoInfo{Name: name, Description: "原有 Git 验证仓库", State: "active", Default: "main", ObjectFormat: "sha1", Created: stat.ModTime().Unix()}, nil
	}
	if err != nil {
		return m, err
	}
	defer f.Close()
	if err = json.NewDecoder(io.LimitReader(f, 8192)).Decode(&m); err != nil || m.Name != name || (m.State != "active" && m.State != "archived" && m.State != "trash") {
		return m, errors.New("invalid repository metadata")
	}
	if m.ObjectFormat == "" {
		m.ObjectFormat = "sha1"
	}
	return m, nil
}
func ensureProbe(root string) error {
	_, err := os.Lstat(filepath.Join(root, "probe.git"))
	if !os.IsNotExist(err) {
		return err
	}
	_, err = createRepository(root, "", command{Name: "probe", Default: "main", Description: "独立验证仓库"})
	return err
}
func branchOK(b string) bool {
	return b != "" && b != "HEAD" && len(b) <= 128 && !strings.HasPrefix(b, "-") && !strings.Contains(b, "\\") && plumbing.NewBranchReferenceName(b).Validate() == nil
}
func createRepository(root, uid string, c command) (repoInfo, error) {
	if c.Default == "" {
		c.Default = "main"
	}
	if c.ObjectFormat == "" {
		c.ObjectFormat = "sha1"
	}
	m := repoInfo{Name: c.Name, Description: c.Description, State: "active", Default: c.Default, ObjectFormat: c.ObjectFormat, Created: time.Now().Unix()}
	format := formatcfg.SHA1
	switch m.ObjectFormat {
	case "sha1":
	case "sha256":
		format = formatcfg.SHA256
	default:
		return m, errors.New("不支持的 Git 对象格式")
	}
	if !link.ValidName(m.Name) || (!branchOK(m.Default)) || (uid != "" && strings.EqualFold(m.Name, "probe")) {
		return m, errors.New("名称或分支无效，probe 为保留名称")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return m, err
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return m, err
	}
	for _, d := range dirs {
		if strings.EqualFold(d.Name(), m.Name+".git") {
			return m, os.ErrExist
		}
	}
	tmp, err := os.MkdirTemp(root, ".creating-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(tmp)
	repo, err := git.PlainInit(tmp, true, git.WithObjectFormat(format), git.WithDefaultBranch(plumbing.NewBranchReferenceName(m.Default)))
	if err != nil {
		return m, err
	}
	cfg, err := repo.Config()
	if err == nil {
		cfg.Pack.Window = 0
		err = repo.SetConfig(cfg)
	}
	if err == nil && (c.Readme || c.Ignore) {
		err = initialCommit(repo, uid, m, c)
	}
	if closeErr := repo.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return m, err
	}
	if err = writeInfo(tmp, m); err != nil {
		return m, err
	}
	return m, os.Rename(tmp, filepath.Join(root, m.Name+".git"))
}

func initialCommit(r *git.Repository, uid string, m repoInfo, c command) error {
	files := map[string]string{}
	if c.Readme {
		files["README.md"] = "# " + m.Name + "\n\n" + m.Description + "\n"
	}
	if c.Ignore {
		files[".gitignore"] = ".env\n.env.*\n!.env.example\n*.log\n.DS_Store\nThumbs.db\nnode_modules/\n__pycache__/\n.venv/\ndist/\nbuild/\n"
	}
	tree := &object.Tree{}
	for name, text := range files {
		obj := r.Storer.NewEncodedObject()
		obj.SetType(plumbing.BlobObject)
		obj.SetSize(int64(len(text)))
		wr, err := obj.Writer()
		if err != nil {
			return err
		}
		_, err = io.WriteString(wr, text)
		closeErr := wr.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		hash, err := r.Storer.SetEncodedObject(obj)
		if err != nil {
			return err
		}
		tree.Entries = append(tree.Entries, object.TreeEntry{Name: name, Mode: filemode.Regular, Hash: hash})
	}
	sort.Sort(object.TreeEntrySorter(tree.Entries))
	to := r.Storer.NewEncodedObject()
	if err := tree.Encode(to); err != nil {
		return err
	}
	h, err := r.Storer.SetEncodedObject(to)
	if err != nil {
		return err
	}
	who := object.Signature{Name: "NAS " + uid, Email: "nas-" + uid + "@fngit.invalid", When: time.Now()}
	commit := &object.Commit{Author: who, Committer: who, TreeHash: h, Message: "初始化仓库\n"}
	co := r.Storer.NewEncodedObject()
	if err = commit.Encode(co); err != nil {
		return err
	}
	ch, err := r.Storer.SetEncodedObject(co)
	if err != nil {
		return err
	}
	return r.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName(m.Default), ch))
}
func jsonReply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, n int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(n)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
func (g *Gateway) workspace(w http.ResponseWriter, r *http.Request, uid, path string) {
	if r.Method == "GET" {
		switch path {
		case "/workspace.js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Write(workspaceJS)
			return
		case "/workspace.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Write(workspaceCSS)
			return
		}
	}
	if path != "/v1/repositories" && path != "/v1/repository" {
		http.NotFound(w, r)
		return
	}
	owner := scope(r, uid)
	if owner == "" || path == "/v1/repositories" && owner != uid {
		problem(w, 404, "未找到仓库")
		return
	}
	root := filepath.Join(g.root, owner)
	if r.Method == "POST" {
		if _, ok := pageOrigin(r); !ok || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			problem(w, 403, "请在飞牛应用页面操作")
			return
		}
		var c command
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&c) != nil || dec.Decode(&struct{}{}) != io.EOF || !link.ValidName(c.Name) || utf8.RuneCountInString(c.Description) > 280 {
			problem(w, 400, "请检查仓库名、描述和请求格式")
			return
		}
		c.Description = strings.TrimSpace(c.Description)
		defer g.lockRepo(owner, c.Name, true)()
		if path == "/v1/repositories" && c.Action == "create" {
			if c.ObjectFormat != "" && c.ObjectFormat != "sha1" && (c.ObjectFormat != "sha256" || g.gitBin == "") {
				problem(w, 400, "仓库格式无效。SHA-256 需要系统 Git。")
				return
			}
			if !branchOK(c.Default) && c.Default != "" || strings.EqualFold(c.Name, "probe") {
				problem(w, 400, "分支名无效或使用了保留名称 probe")
				return
			}
			m, err := createRepository(root, uid, c)
			if errors.Is(err, os.ErrExist) {
				problem(w, 409, "同名仓库已存在，请检查归档和回收站")
				return
			}
			if err != nil {
				problem(w, 500, "创建失败，请检查应用存储")
				return
			}
			jsonReply(w, m)
			return
		}
		if path != "/v1/repository" {
			problem(w, 400, "未知操作")
			return
		}
		dir := filepath.Join(root, c.Name+".git")
		role := roleFor(dir, owner, uid)
		if role == "" {
			problem(w, 404, "未找到仓库")
			return
		}
		if !allowedAction(role, c) {
			problem(w, 403, "没有此操作的权限")
			return
		}
		if c.Action == "leave" {
			if uid == owner || c.Confirm != role {
				problem(w, 409, "权限已变化或无法退出自己的仓库")
				return
			}
			manageMember(w, dir, owner, command{Name: c.Name, User: uid, Role: "remove", Confirm: role})
			return
		}
		if c.Action == "archive" || c.Action == "trash" {
			if cfg, err := loadSync(dir); err != nil || cfg.Enabled || cfg.Paused {
				problem(w, 409, "请先停用 GitHub 同步再归档或移至回收站")
				return
			}
		}
		if c.Action == "ticket" || c.Action == "comment" || c.Action == "state" || c.Action == "merge" || c.Action == "classify" || c.Action == "approve" || c.Action == "editTicket" || c.Action == "release" || c.Action == "editRelease" {
			unlock := g.locks.take("meta/"+dir, false, true)
			if unlock == nil {
				problem(w, 409, "正在同步协作记录，请稍后重试")
				return
			}
			defer unlock()
		}
		switch c.Action {
		case "protect", "unprotect":
			release := g.locks.take("sync/"+dir, true, true)
			if release == nil {
				problem(w, 409, "正在同步，请稍后修改分支保护")
				return
			}
			defer release()
			m, e := readInfo(dir)
			if e != nil || role != "owner" || m.State != "active" || c.Confirm != m.Default {
				problem(w, 409, "请核对默认分支")
				return
			}
			if c.Action == "protect" && (g.gitBin == "" || g.branchID(r.Context(), dir, m.Default) == "") {
				problem(w, 409, "请先使用系统 Git 创建默认分支")
				return
			}
			m.Protected = c.Action == "protect"
			if writeInfo(dir, m) != nil {
				problem(w, 500, "无法保存保护规则")
				return
			}
			jsonReply(w, m)
			return
		case "member", "ticket", "comment", "state", "merge", "approve", "classify", "editTicket":
			m, e := readInfo(dir)
			if e != nil || m.State == "trash" {
				problem(w, 404, "未找到仓库")
				return
			}
			if c.Action == "member" {
				manageMember(w, dir, owner, c)
				return
			}
			if m.State != "active" {
				problem(w, 403, "仓库已归档")
				return
			}
			g.updateTicket(w, r.Context(), dir, uid, role, m, c)
			return
		}
		changeRepository(w, root, c)
		return
	}
	if r.Method != "GET" {
		problem(w, 405, "不支持此方法")
		return
	}
	if path == "/v1/repositories" {
		g.listRepositories(w, root, uid)
		return
	}
	defer g.lockRepo(owner, r.URL.Query().Get("name"), false)()
	g.readRepository(w, r, root, uid)
}

func changeRepository(w http.ResponseWriter, root string, c command) {
	dir := filepath.Join(root, c.Name+".git")
	m, err := readInfo(dir)
	if err != nil {
		problem(w, 404, "仓库不存在")
		return
	}
	switch {
	case (c.Action == "release" || c.Action == "editRelease") && m.State == "active":
		publishRelease(w, dir, m, c)
		return
	case (c.Action == "star" || c.Action == "unstar") && m.State != "trash":
		m.Starred = c.Action == "star"
	case c.Action == "edit" && m.State == "active":
		m.Description = c.Description
	case c.Action == "archive" && m.State == "active":
		m.State = "archived"
	case c.Action == "restore" && m.State != "active":
		m.State = "active"
	case c.Action == "trash" && m.State != "trash" && c.Confirm == m.Name:
		m.State = "trash"
	case c.Action == "branch" && m.State == "active" && (!m.Protected || c.Branch != m.Default) && branchOK(c.Branch) && branchOK(c.Ref):
		repo, e := git.PlainOpen(dir)
		if e != nil {
			problem(w, 500, "无法打开仓库")
			return
		}
		defer repo.Close()
		from, e := repo.Reference(plumbing.NewBranchReferenceName(c.Ref), true)
		if e != nil {
			problem(w, 404, "来源分支不存在")
			return
		}
		newRef := plumbing.NewBranchReferenceName(c.Branch)
		if _, e = repo.Reference(newRef, false); !errors.Is(e, plumbing.ErrReferenceNotFound) {
			problem(w, 409, "分支已存在")
			return
		}
		if e = repo.Storer.SetReference(plumbing.NewHashReference(newRef, from.Hash())); e != nil {
			problem(w, 409, "分支名称冲突")
			return
		}
		jsonReply(w, m)
		return
	default:
		problem(w, 400, "请检查操作、仓库状态或输入的名称")
		return
	}
	if writeInfo(dir, m) != nil {
		problem(w, 500, "保存失败")
		return
	}
	jsonReply(w, m)
}
func (g *Gateway) listRepositories(w http.ResponseWriter, root, uid string) {
	dirs, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		problem(w, 500, "读取仓库目录失败")
		return
	}
	result := []card{}
	for _, d := range dirs {
		if !d.IsDir() || !strings.HasSuffix(d.Name(), ".git") {
			continue
		}
		dir := filepath.Join(root, d.Name())
		m, e := readInfo(dir)
		if e != nil {
			continue
		}
		row := card{repoInfo: m, Updated: m.Created, Owner: uid, Role: "owner"}
		// An in-flight push must not stall the entire dashboard. Metadata files
		// are atomically replaced; omit mutable head details for a busy repository.
		if unlock := g.locks.take(repoKey(uid, m.Name), false, true); unlock != nil {
			if m.State != "trash" {
				if repo, e := git.PlainOpen(dir); e == nil {
					if head, e := repo.Head(); e == nil {
						if c, e := repo.CommitObject(head.Hash()); e == nil {
							row.Message = subject(c.Message)
							row.Commit = c.Hash.String()
							row.Updated = c.Committer.When.Unix()
							row.Author = c.Author.Name
						}
					}
					repo.Close()
				}
			}
			unlock()
		} else {
			row.Busy = true
		}
		result = append(result, row)
	}
	result = append(result, g.shared(uid)...)
	sort.SliceStable(result, func(i, j int) bool { return result[i].Updated > result[j].Updated })
	jsonReply(w, map[string]any{"uid": uid, "repositories": result, "backend": g.GitBackend()})
}
