package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
)

// A tag is not a release. Record the exact commit when the owner publishes,
// even if a subsequent push moves the tag.
type release struct {
	Prerelease                bool
	Assets                    []attachment
	Tag, Title, Notes, Commit string
	Published                 int64
}

func releases(dir string) ([]release, error) {
	list := []release{}
	f, err := os.Open(filepath.Join(dir, "fngit-releases.json"))
	if os.IsNotExist(err) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 32<<20))
	if dec.Decode(&list) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid release index")
	}
	return list, nil
}

func publishRelease(w http.ResponseWriter, dir string, m repoInfo, c command) {
	c.Title = strings.TrimSpace(c.Title)
	c.Notes = strings.TrimSpace(c.Notes)
	ref := plumbing.NewTagReferenceName(c.Tag)
	if c.Tag == "" || len(c.Tag) > 255 || ref.Validate() != nil || strings.Contains(c.Tag, "\\") || utf8.RuneCountInString(c.Title) > 120 || utf8.RuneCountInString(c.Notes) > 4000 {
		problem(w, 400, "标签无效、标题超过 120 字或说明超过 4000 字")
		return
	}
	if c.Title == "" {
		c.Title = c.Tag
	}
	list, err := releases(dir)
	if err != nil || c.Action != "editRelease" && len(list) >= 1000 {
		problem(w, 409, "无法读取发布记录或已达 1000 条上限")
		return
	}
	for i, r := range list {
		if r.Tag == c.Tag && c.Action == "editRelease" {
			if c.Confirm != fingerprint(r.Title, r.Notes) {
				problem(w, 409, "版本信息已变化，请刷新后编辑")
				return
			}
			list[i].Title = c.Title
			list[i].Notes = c.Notes
			if writeReleases(dir, list) != nil {
				problem(w, 500, "修改发布说明失败")
				return
			}
			jsonReply(w, m)
			return
		}
		if r.Tag == c.Tag {
			problem(w, 409, "此标签已发布")
			return
		}
	}
	if c.Action == "editRelease" {
		problem(w, 404, "发布版本不存在")
		return
	}
	repo, err := git.PlainOpen(dir)
	if err != nil {
		problem(w, 500, "打开仓库失败")
		return
	}
	defer repo.Close()
	tag, err := repo.Reference(ref, false)
	if err != nil || tag.Type() != plumbing.HashReference {
		problem(w, 404, "请先推送 Git 标签")
		return
	}
	id := tag.Hash()
	for depth := 0; depth < 8; depth++ {
		object, err := repo.TagObject(id)
		if err != nil {
			break
		}
		id = object.Target
	}
	if _, err := repo.CommitObject(id); err != nil {
		problem(w, 400, "此标签未指向可用的提交")
		return
	}
	list = append([]release{{Tag: c.Tag, Title: c.Title, Notes: c.Notes, Commit: id.String(), Published: time.Now().Unix()}}, list...)
	if writeReleases(dir, list) != nil {
		problem(w, 500, "无法保存发布记录")
		return
	}
	jsonReply(w, m)
}

type language struct {
	Name  string
	Bytes int64
}
type contributor struct {
	Name    string
	Commits int
}
type statistics struct {
	Languages                        []language
	Contributors                     []contributor
	Authors, Commits                 int
	LanguagesPartial, AuthorsPartial bool
}
type statsCache struct {
	mu   sync.Mutex
	data map[string]statistics
}

func (g *Gateway) repositorySidebar(w http.ResponseWriter, ctx context.Context, dir string, repo *git.Repository, m repoInfo, branches []string, view string, out map[string]any) {
	list, err := releases(dir)
	if err != nil {
		problem(w, 500, "无法读取发布记录")
		return
	}
	out["releaseCount"] = len(list)
	if view == "releases" {
		out["releases"] = list
		hashes := map[string]string{}
		for _, r := range list {
			hashes[r.Tag] = fingerprint(r.Title, r.Notes)
		}
		out["releaseHashes"] = hashes
		tags := []string{}
		refs, e := repo.Tags()
		if e != nil {
			problem(w, 500, "读取标签失败")
			return
		}
		defer refs.Close()
		for len(tags) < 4096 {
			tag, e := refs.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				problem(w, 500, "读取标签失败")
				return
			}
			tags = append(tags, strings.TrimPrefix(tag.Name().String(), "refs/tags/"))
		}
		sort.Sort(sort.Reverse(sort.StringSlice(tags)))
		out["tags"] = tags
		out["tagsLimited"] = len(tags) == 4096
		jsonReply(w, out)
		return
	}
	if len(list) > 0 {
		latest := list[0]
		for _, row := range list {
			if !row.Prerelease {
				latest = row
				break
			}
		}
		latest.Notes = ""
		latest.Assets = nil
		out["latest"] = latest
	}
	var stats statistics
	if len(branches) > 0 {
		head, e := repo.Head()
		if e != nil {
			head, e = repo.Reference(plumbing.NewBranchReferenceName(branches[0]), true)
		}
		if e != nil {
			problem(w, 500, "无法读取默认分支")
			return
		}
		out["ref"] = head.Name().Short()
		key := dir + "\x00" + head.Hash().String()
		cache := &g.stats
		cache.mu.Lock()
		cached, ok := cache.data[key]
		cache.mu.Unlock()
		if ok {
			stats = cached
		} else {
			stats = collectStats(ctx, repo, head.Hash())
			if ctx.Err() != nil {
				return
			}
			if !stats.AuthorsPartial && !stats.LanguagesPartial {
				cache.mu.Lock()
				if cache.data == nil || len(cache.data) >= 128 {
					cache.data = map[string]statistics{}
				}
				cache.data[key] = stats
				cache.mu.Unlock()
			}
		}
	}
	out["stats"] = stats
	jsonReply(w, out)
}

var extensions = map[string]string{
	".c": "C", ".h": "C", ".cpp": "C++", ".cc": "C++", ".cxx": "C++", ".hpp": "C++", ".hh": "C++", ".hxx": "C++", ".cs": "C#", ".csx": "C#", ".go": "Go", ".rs": "Rust", ".zig": "Zig", ".s": "Assembly", ".asm": "Assembly", ".v": "Verilog", ".sv": "SystemVerilog", ".vhd": "VHDL", ".ino": "C++",
	".py": "Python", ".pyi": "Python", ".pyw": "Python", ".vue": "Vue", ".jsx": "JavaScript", ".js": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript", ".tsx": "TypeScript", ".ts": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript", ".html": "HTML", ".htm": "HTML", ".css": "CSS", ".scss": "SCSS", ".less": "Less", ".svelte": "Svelte", ".astro": "Astro",
	".ps1": "PowerShell", ".psm1": "PowerShell", ".sh": "Shell", ".zsh": "Shell", ".bash": "Shell", ".bat": "Batchfile", ".cmd": "Batchfile", ".lua": "Lua", ".php": "PHP", ".rb": "Ruby", ".java": "Java", ".kt": "Kotlin", ".kts": "Kotlin", ".dart": "Dart", ".swift": "Swift", ".m": "Objective-C", ".mm": "Objective-C++", ".r": "R", ".sql": "SQL", ".scala": "Scala", ".ex": "Elixir", ".vim": "Vim Script", ".cmake": "CMake", ".pl": "Perl", ".fs": "F#", ".hs": "Haskell", ".jl": "Julia", ".gd": "GDScript", ".cu": "Cuda", ".sol": "Solidity", ".proto": "Protocol Buffer",
}

func languageFor(name string) string {
	s := strings.ToLower(name)
	switch s {
	case "makefile", "gnumakefile":
		return "Makefile"
	case "dockerfile":
		return "Dockerfile"
	case "cmakelists.txt":
		return "CMake"
	}
	if strings.HasSuffix(s, ".min.js") || strings.HasSuffix(s, ".min.css") || strings.HasSuffix(s, ".generated.go") {
		return ""
	}
	return extensions[filepath.Ext(s)]
}

// Bound both walks independently. Use blob sizes only, including for large
// source files. Metadata loads separately from the repository file listing.
func collectStats(ctx context.Context, repo *git.Repository, id plumbing.Hash) (s statistics) {
	sizes := map[string]int64{}
	deadline := time.Now().Add(750 * time.Millisecond)
	n := 0
	var walk func(*object.Tree, int)
	walk = func(t *object.Tree, depth int) {
		if depth > 64 {
			s.LanguagesPartial = true
			return
		}
		for _, entry := range t.Entries {
			n++
			if n > 30000 || ctx.Err() != nil || time.Now().After(deadline) {
				s.LanguagesPartial = true
				return
			}
			if entry.Mode == filemode.Dir {
				switch strings.ToLower(entry.Name) {
				case "vendor", "node_modules", "third_party", "third-party", "dist", "build", "target", "coverage", ".venv", "venv", "__pycache__", ".git", ".next":
					continue
				}
				sub, err := repo.TreeObject(entry.Hash)
				if err != nil {
					s.LanguagesPartial = true
					continue
				}
				walk(sub, depth+1)
				continue
			}
			if entry.Mode != filemode.Regular && entry.Mode != filemode.Executable {
				continue
			}
			if lang := languageFor(entry.Name); lang != "" {
				size, err := t.Size(entry.Name)
				if err != nil {
					s.LanguagesPartial = true
					continue
				}
				if size > 0 {
					sizes[lang] += size
				}
			}
		}
	}
	if c, e := repo.CommitObject(id); e != nil {
		s.LanguagesPartial = true
	} else if tree, e := c.Tree(); e != nil {
		s.LanguagesPartial = true
	} else {
		walk(tree, 0)
	}
	for name, size := range sizes {
		s.Languages = append(s.Languages, language{name, size})
	}
	sort.Slice(s.Languages, func(i, j int) bool {
		a, b := s.Languages[i], s.Languages[j]
		if a.Bytes == b.Bytes {
			return a.Name < b.Name
		}
		return a.Bytes > b.Bytes
	})
	hist, err := repo.Log(&git.LogOptions{From: id})
	if err != nil {
		s.AuthorsPartial = true
		return
	}
	defer hist.Close()
	authors := map[string]contributor{}
	deadline = time.Now().Add(600 * time.Millisecond)
	for i := 0; ; i++ {
		if i >= 2000 || ctx.Err() != nil || time.Now().After(deadline) {
			s.AuthorsPartial = true
			break
		}
		c, e := hist.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			s.AuthorsPartial = true
			break
		}
		key := strings.ToLower(strings.TrimSpace(c.Author.Email))
		name := strings.TrimSpace(c.Author.Name)
		if key == "" {
			key = "name:" + name
		}
		if name == "" {
			name = "匿名贡献者"
		}
		a := authors[key]
		if a.Commits == 0 {
			a.Name = subject(name)
		}
		a.Commits++
		s.Commits++
		authors[key] = a
	}
	s.Authors = len(authors)
	for _, a := range authors {
		s.Contributors = append(s.Contributors, a)
	}
	sort.Slice(s.Contributors, func(i, j int) bool {
		a, b := s.Contributors[i], s.Contributors[j]
		if a.Commits == b.Commits {
			return a.Name < b.Name
		}
		return a.Commits > b.Commits
	})
	if len(s.Contributors) > 100 {
		s.Contributors = s.Contributors[:100]
	}
	return
}
