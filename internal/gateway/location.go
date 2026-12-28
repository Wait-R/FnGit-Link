package gateway

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// The pointer lives in PKGVAR, never inside the tree which it selects.
// Only the startup path may change the live root, before sync or Git starts.
const pointerFile = "fngit-location.json"
const identityFile = ".fngit-data-id"

type locationState struct {
	Active, ID, Pending, Previous, Result string
}
type Location struct {
	mu            sync.Mutex
	home, initial string
	allowed       []string
	state         locationState
}

func OpenLocation(initial, authorized string) (*Location, error) {
	initial = filepath.Clean(initial)
	l := &Location{home: filepath.Dir(initial), initial: initial, state: locationState{Active: initial}}
	for _, p := range filepath.SplitList(authorized) {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || filepath.Dir(p) == p || strings.ContainsAny(p, "\x00\n\r") {
			continue
		}
		dest := filepath.Join(p, "FnGitLink-data")
		if !slices.Contains(l.allowed, dest) {
			l.allowed = append(l.allowed, dest)
		}
	}
	data, err := os.ReadFile(filepath.Join(l.home, pointerFile))
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(initial, 0700); err != nil {
			return nil, err
		}
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	var state locationState
	if err = json.Unmarshal(data, &state); err != nil {
		return nil, err
	}
	l.state = state
	if state.Active == initial && state.ID == "" {
		st, e := os.Stat(initial)
		if e != nil || !st.IsDir() {
			return nil, errors.New("原应用数据目录不可用")
		}
	} else {
		if !slices.Contains(l.allowed, state.Active) || !realParent(state.Active) || state.ID == "" {
			return nil, errors.New("当前数据位置未获授权或路径已变化，停止启动")
		}
		id, e := os.ReadFile(filepath.Join(state.Active, identityFile))
		st, se := os.Lstat(state.Active)
		if e != nil || se != nil || !st.IsDir() || string(id) != state.ID {
			return nil, errors.New("无法确认当前数据目录，请检查挂载和权限")
		}
	}
	return l, nil
}
func realParent(path string) bool {
	p := filepath.Dir(path)
	real, e := filepath.EvalSymlinks(p)
	return e == nil && real == p
}
func within(parent, path string) bool {
	rel, e := filepath.Rel(parent, path)
	return e == nil && filepath.IsLocal(rel)
}
func (l *Location) validate(dest string) error {
	if !slices.Contains(l.allowed, dest) || !realParent(dest) {
		return errors.New("请选择飞牛已授权且不经过符号链接的目录")
	}
	real, e := filepath.EvalSymlinks(l.state.Active)
	home, he := filepath.EvalSymlinks(l.home)
	if e != nil || he != nil || within(real, dest) || within(dest, real) || within(home, dest) || within(dest, home) {
		return errors.New("目标不得与当前目录或应用配置目录重叠")
	}
	if _, e := os.Lstat(dest); !errors.Is(e, os.ErrNotExist) {
		return errors.New("目标已存在或不可访问，请另选一个空的授权目录")
	}
	return nil
}
func (l *Location) save(next locationState) error {
	f, e := os.CreateTemp(l.home, ".location-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(next)
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(f.Name(), filepath.Join(l.home, pointerFile))
	}
	if e == nil {
		l.state = next
		syncDirectory(l.home)
	}
	return e
}
func syncDirectory(path string) {
	if d, e := os.Open(path); e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
func (l *Location) schedule(dest string) error {
	next := l.state
	if dest != "" {
		if e := l.validate(dest); e != nil {
			return e
		}
		if next.Pending != "" {
			return errors.New("已有迁移计划，请先取消")
		}
		next.Result = "已计划，下次启动时迁移"
	} else {
		next.Result = "已取消迁移"
	}
	next.Pending = dest
	return l.save(next)
}
func verifiedCopy(src, dst string, mode fs.FileMode) error {
	in, e := os.Open(src)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|mode.Perm()&0100)
	if e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, h), in)
	if e == nil {
		e = out.Sync()
	}
	if ce := out.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	check, e := os.Open(dst)
	if e != nil {
		return e
	}
	defer check.Close()
	sum := sha256.New()
	copied, e := io.Copy(sum, check)
	if e != nil || n != copied || !bytes.Equal(h.Sum(nil), sum.Sum(nil)) {
		return errors.New("文件校验失败")
	}
	return nil
}
func (l *Location) migrate() error {
	dest := l.state.Pending
	if e := l.validate(dest); e != nil {
		return e
	}
	dir := filepath.Dir(dest)
	stage, e := os.MkdirTemp(dir, ".fngit-migration-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	src := l.state.Active
	e = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			if !d.IsDir() {
				return errors.New("数据目录不可用")
			}
			return nil
		}
		target := filepath.Join(stage, rel)
		if d.IsDir() {
			return os.Mkdir(target, 0700)
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("不能迁移特殊文件 %q", rel)
		}
		if rel == identityFile {
			return nil
		}
		if err = verifiedCopy(path, target, st.Mode()); err != nil {
			return err
		}
		// Preserve timestamps for upload expiry and repository ordering.
		return os.Chtimes(target, st.ModTime(), st.ModTime())
	})
	if e != nil {
		return e
	}
	next := l.state
	next.ID = rand.Text()
	file := filepath.Join(stage, identityFile)
	if e = os.WriteFile(file, []byte(next.ID), 0600); e != nil {
		return e
	}
	if e = l.validate(dest); e != nil {
		return e
	}
	syncDirectory(stage)
	if e = os.Rename(stage, dest); e != nil {
		return e
	}
	syncDirectory(dir)
	next.Previous, next.Active, next.Pending, next.Result = next.Active, dest, "", "迁移完成，已逐文件校验，原目录保留"
	return l.save(next)
}

// Activate is called exactly once, before the first request is served.
func (l *Location) Activate() string {
	if l.state.Pending != "" {
		if e := l.migrate(); e != nil {
			log.Printf("data migration: %v", e)
			next := l.state
			next.Pending = ""
			next.Result = "迁移失败，继续使用原目录。请检查空间、授权、目录占用及应用日志"
			if err := l.save(next); err != nil {
				log.Printf("data location: %v", err)
			}
		}
	}
	return l.state.Active
}
func (g *Gateway) SetLocation(l *Location) { g.location = l }
func (g *Gateway) locationAPI(w http.ResponseWriter, r *http.Request) {
	l := g.location
	if l == nil || len(r.Header.Values("X-Trim-Isadmin")) != 1 || r.Header.Get("X-Trim-Isadmin") != "true" {
		if r.Method == "GET" {
			jsonReply(w, map[string]bool{"admin": false})
		} else {
			problem(w, 403, "仅限飞牛管理员")
		}
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.Method == "POST" {
		if _, ok := pageOrigin(r); !ok || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			problem(w, 403, "请在应用页面操作")
			return
		}
		var c struct{ Action, Dest, Current string }
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		if d.Decode(&c) != nil || d.Decode(&struct{}{}) != io.EOF || c.Current != l.state.Active || !(c.Action == "schedule" && c.Dest != "" || c.Action == "cancel" && c.Dest == "") {
			problem(w, 400, "请刷新后核对当前路径")
			return
		}
		if err := l.schedule(c.Dest); err != nil {
			problem(w, 409, err.Error())
			return
		}
	} else if r.Method != "GET" {
		problem(w, 405, "请求方式不支持")
		return
	}
	var options []string
	for _, dest := range l.allowed {
		if l.validate(dest) == nil {
			options = append(options, dest)
		}
	}
	jsonReply(w, map[string]any{"admin": true, "state": l.state, "options": options})
}
