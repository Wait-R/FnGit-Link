package client

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fngitlink/internal/link"
)

// 只有校验桌面 IPC 密钥的入口才能开启本机文件操作，网页控制台永远不启用。
func (c *Client) EnableDesktop() { c.desktop = true }

type attachment struct {
	File, Digest string
	Size         int64
}
type taskRequest struct {
	ID, Name, Owner, Tag, File, Digest, Origin, Folder, Session string
	Items                                                       []attachment
	Limit                                                       int
	Auto                                                        bool
}
type downloadTask struct {
	attachment
	ID, Owner, Name, Tag, Path, State, Problem string
	Done, Speed, Seconds                       int64
}
type taskRun struct {
	cancel  context.CancelFunc
	done    atomic.Int64
	prefix  atomic.Int64
	network atomic.Int64
	at      time.Time
}
type downloadQueue struct {
	Tasks                          []downloadTask
	Limit                          int
	Auto                           bool
	peer                           *link.Socket
	path, origin, session, warning string
	runs                           map[string]*taskRun
}

// 状态转换和最终发布均在 actions 锁内。耗时的传输、摘要校验和临时文件写入不占用该锁。
func (c *Client) attachQueue(s *link.Socket) {
	id := sha256.Sum256([]byte(c.origin + "\x00" + c.fwd.profile + "\x00" + c.fwd.uid))
	q := &downloadQueue{Limit: 2, peer: s, origin: c.origin, session: rand.Text(), runs: map[string]*taskRun{},
		path: filepath.Join(c.fwd.storage, fmt.Sprintf("tasks-%x.json", id))}
	c.queue = q
	b, err := os.ReadFile(q.path)
	if os.IsNotExist(err) {
		return
	}
	if err != nil || json.Unmarshal(b, q) != nil || q.Limit < 1 || q.Limit > 4 || len(q.Tasks) > 200 {
		q.warning = "本机下载记录不可读，已保留原文件并停止恢复"
		return
	}
	seen := map[string]bool{}
	for i := range q.Tasks {
		t := &q.Tasks[i]
		if !t.valid() || seen[t.ID] || t.ID == "" {
			q.warning = "本机下载记录无效，已停止恢复"
			return
		}
		seen[t.ID] = true
		if t.State == "下载中" || t.State == "等待中" {
			t.State = "已暂停"
			if q.Auto {
				t.State = "等待中"
			}
		}
	}
	c.schedule(q)
}

func (c *Client) detachQueue() {
	if q := c.queue; q != nil {
		for _, r := range q.runs {
			r.cancel()
		}
		c.queue = nil
	}
}

func (t downloadTask) valid() bool {
	return releaseOwner.MatchString(t.Owner) && link.ValidName(t.Name) && t.Tag != "" &&
		t.Size >= 0 && t.Size <= 2<<30 && releaseHash.MatchString(t.Digest) &&
		filepath.IsLocal(t.File) && filepath.Base(t.File) == t.File && t.File != "." && !strings.ContainsAny(t.File, "/\\:\x00\r\n") &&
		filepath.IsAbs(t.Path) && filepath.Clean(t.Path) == t.Path && filepath.Base(t.Path) == t.File
}

func (q *downloadQueue) save() error { return saveLocal(q.path, q) }

func saveLocal(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (q *downloadQueue) change(action string, in taskRequest) error {
	// 先保存再执行，写盘失败时仍能看到修改前的队列。
	next := *q
	next.Tasks = append([]downloadTask{}, q.Tasks...)
	var stop *taskRun
	switch action {
	case "task-settings":
		if in.Limit < 1 || in.Limit > 4 {
			return errors.New("并发数应为 1 至 4")
		}
		next.Limit, next.Auto = in.Limit, in.Auto
	case "task-add":
		if in.Session != q.session || in.Origin != q.origin {
			return errors.New("账号或连接已变化，请重新选择")
		}
		if len(in.Items) == 0 || len(in.Items)+len(q.Tasks) > 200 {
			return errors.New("请选择附件，任务上限为 200 条，请先移除旧记录")
		}
		for _, a := range in.Items {
			t := downloadTask{attachment: a, ID: rand.Text(), Name: in.Name, Owner: in.Owner, Tag: in.Tag, Path: filepath.Join(in.Folder, a.File), State: "等待中"}
			if !t.valid() {
				return errors.New("附件信息或保存位置无效")
			}
			next.Tasks = append(next.Tasks, t)
		}
	default:
		idx := -1
		for i, t := range next.Tasks {
			if t.ID == in.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errors.New("请重新选择任务")
		}
		t := &next.Tasks[idx]
		stop = q.runs[t.ID]
		switch action {
		case "task-pause", "task-cancel":
			if t.State == "已完成" || t.State == "已取消" {
				return errors.New("该任务已结束")
			}
			t.State = "已暂停"
			if action == "task-cancel" {
				t.State = "已取消"
			}
			t.Problem = ""
		case "task-resume":
			if stop != nil || t.State == "等待中" {
				return errors.New("请等待当前操作结束")
			}
			if in.Folder != "" {
				t.Path = filepath.Join(in.Folder, t.File)
			}
			if !t.valid() {
				return errors.New("保存位置无效")
			}
			t.State, t.Problem = "等待中", ""
		case "task-remove":
			if stop != nil || t.State == "等待中" {
				return errors.New("请先暂停或取消任务")
			}
			next.Tasks = append(next.Tasks[:idx], next.Tasks[idx+1:]...)
		default:
			return errors.New("未知任务操作")
		}
	}
	paths := map[string]bool{}
	for _, t := range next.Tasks {
		if t.State != "等待中" && t.State != "下载中" {
			continue
		}
		key := t.Path
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if paths[key] {
			return errors.New("队列中已有相同目标，请选择其他目录")
		}
		paths[key] = true
	}
	if err := next.save(); err != nil {
		return errors.New("无法保存下载记录，请检查配置目录")
	}
	// 运行中的下载会无锁读取固定的连接和来源，不要整份覆盖队列。
	q.Tasks, q.Limit, q.Auto = next.Tasks, next.Limit, next.Auto
	if stop != nil {
		stop.cancel()
	}
	return nil
}

func (c *Client) cacheStats(clean bool) (int64, error) {
	c.partsMu.Lock()
	defer c.partsMu.Unlock()
	folder := filepath.Join(c.fwd.storage, "downloads")
	list, err := os.ReadDir(folder)
	if err != nil && !os.IsNotExist(err) {
		return 0, errors.New("无法读取缓存目录")
	}
	var total int64
	for _, f := range list {
		if !strings.HasSuffix(f.Name(), ".part") || !releaseHash.MatchString(strings.TrimSuffix(f.Name(), ".part")) {
			continue
		}
		path := filepath.Join(folder, f.Name())
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() {
			continue
		}
		if clean && !c.activeParts[path] {
			if os.Remove(path) != nil {
				return 0, errors.New("部分缓存清理失败，请稍后重试")
			}
		} else {
			total += st.Size()
		}
	}
	return total, nil
}

func (c *Client) taskAPI(w http.ResponseWriter, action string, in taskRequest) {
	q := c.queue
	var err error
	var rows []downloadTask
	var limit int
	var auto bool
	if q != nil && q.warning != "" {
		http.Error(w, q.warning, 409)
		return
	}
	if action != "task-list" && action != "task-clean" {
		if q == nil || q.peer.IsClosed() {
			http.Error(w, "请先连接原设备与账号", 409)
			return
		}
		if err = q.change(action, in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		c.schedule(q)
	}
	size, err := c.cacheStats(action == "task-clean")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if q != nil {
		limit, auto = q.Limit, q.Auto
		rows = append(rows, q.Tasks...)
		for i := range rows {
			t := &rows[i]
			if r := q.runs[t.ID]; r != nil {
				t.Done = max(r.done.Load(), r.prefix.Load())
				t.Speed = int64(float64(r.network.Load()) / time.Since(r.at).Seconds())
				if t.Speed > 0 {
					t.Seconds = (t.Size - t.Done + t.Speed - 1) / t.Speed
				}
			} else if t.State == "已完成" {
				t.Done = t.Size
			} else if st, e := os.Lstat(releasePart(c.fwd.storage, q.origin, t.Owner, t.Name, t.Tag, t.File, t.Digest)); e == nil && usablePart(st) && st.Size() < t.Size {
				t.Done = st.Size()
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Tasks []downloadTask
		Limit int
		Auto  bool
		Cache int64
	}{rows, limit, auto, size})
}

func (c *Client) schedule(q *downloadQueue) {
	if q.peer.IsClosed() || q.warning != "" {
		return
	}
	for i := range q.Tasks {
		if len(q.runs) >= q.Limit {
			return
		}
		t := &q.Tasks[i]
		if t.State != "等待中" || q.runs[t.ID] != nil {
			continue
		}
		// 相同附件即使保存位置不同也轮流使用同一份缓存。
		blocked := false
		for _, other := range q.Tasks {
			if q.runs[other.ID] != nil && other.Owner == t.Owner && other.Name == t.Name && other.Tag == t.Tag && other.attachment == t.attachment {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		r := &taskRun{cancel: cancel, at: time.Now()}
		if st, e := os.Lstat(releasePart(c.fwd.storage, q.origin, t.Owner, t.Name, t.Tag, t.File, t.Digest)); e == nil && usablePart(st) && st.Size() < t.Size {
			r.prefix.Store(st.Size())
		}
		q.runs[t.ID] = r
		t.State = "下载中"
		c.workers.Add(1)
		go c.runTask(ctx, q, *t, r)
	}
}

type taskSink struct {
	peer    *link.Socket
	ctx     context.Context
	header  http.Header
	code    int
	w       io.Writer
	run     *taskRun
	size    int64
	diskErr error
}

func (s *taskSink) Header() http.Header { return s.header }
func (s *taskSink) WriteHeader(n int)   { s.code = n }
func (s *taskSink) Write(b []byte) (int, error) {
	if s.code >= 400 {
		return len(b), nil
	}
	if s.ctx.Err() != nil {
		return 0, s.ctx.Err()
	}
	written := s.run.done.Load()
	if written == 0 {
		// 等待飞牛确认范围时保留原进度；若退回整文件，按实际响应从零开始。
		resumed, _ := strconv.ParseInt(s.header.Get("X-FnGit-Resumed"), 10, 64)
		s.run.prefix.Store(resumed)
	}
	if written+int64(len(b)) > s.size {
		return 0, io.ErrShortWrite
	}
	n, e := s.w.Write(b)
	s.diskErr = e
	s.run.done.Add(int64(n))
	// 重放的缓存只参与摘要校验和文件进度，不能计入网络速度。
	s.run.network.Add(max(0, written+int64(n)-max(written, s.run.prefix.Load())))
	return n, e
}

func (c *Client) receive(ctx context.Context, q *downloadQueue, t downloadTask, r *taskRun, f *os.File) (string, bool) {
	if f.Truncate(0) != nil {
		return "临时文件写入失败", false
	}
	if _, err := f.Seek(0, 0); err != nil {
		return "临时文件定位失败", false
	}
	r.done.Store(0)
	h := sha256.New()
	sink := &taskSink{peer: q.peer, ctx: ctx, header: http.Header{}, w: io.MultiWriter(f, h), size: t.Size, run: r}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://link/release-file", nil)
	c.releaseTransfer(sink, req, "release-file", q.origin, t.Owner, t.Name, t.Tag, t.File, t.Digest)
	switch {
	case sink.diskErr != nil:
		return "写入失败，请检查可用空间", false
	case sink.code == 412:
		return "附件已变化，请重新选择", false
	case sink.code == 404:
		return "无读取权限或附件已移除", false
	case sink.code >= 400:
		return "连接中断或附件正被占用", sink.code >= 500 || sink.code == 409
	case sink.header.Get("Content-Length") != strconv.FormatInt(t.Size, 10) || r.done.Load() != t.Size:
		return "附件长度不符或传输中断", true
	case fmt.Sprintf("%x", h.Sum(nil)) != t.Digest:
		return "SHA-256 校验失败", false
	}
	return "", false
}

func (c *Client) runTask(ctx context.Context, q *downloadQueue, t downloadTask, r *taskRun) {
	defer c.workers.Done()
	defer r.cancel()
	problem := ""
	var temp string
	if _, e := os.Lstat(t.Path); !os.IsNotExist(e) {
		problem = "目标已存在或不可用，请更换目录"
	} else if f, e := os.CreateTemp(filepath.Dir(t.Path), ".fngit-*.part"); e != nil {
		problem = "无法创建临时文件，请检查目录"
	} else {
		temp = f.Name()
		defer os.Remove(temp)
		for attempt := 0; attempt < 3; attempt++ {
			var retry bool
			problem, retry = c.receive(ctx, q, t, r, f)
			if !retry || attempt == 2 || ctx.Err() != nil || q.peer.IsClosed() {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(attempt+1) * time.Second):
			}
			if ctx.Err() != nil {
				break
			}
		}
		if problem == "" && f.Sync() != nil {
			problem = "保存文件失败"
		}
		if f.Close() != nil && problem == "" {
			problem = "关闭临时文件失败"
		}
		if problem == "" && runtime.GOOS == "windows" && os.WriteFile(temp+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0600) != nil {
			problem = "无法标记文件来源，请选择 NTFS 目录"
		}
	}
	c.actions.Lock()
	defer c.actions.Unlock()
	if c.queue != q {
		return
	}
	delete(q.runs, t.ID)
	for i := range q.Tasks {
		row := &q.Tasks[i]
		if row.ID != t.ID || row.State != "下载中" {
			continue
		}
		if q.peer.IsClosed() {
			row.State = "等待中"
			break
		}
		// 同目录硬链接只允许新建。即使下载过程中出现同名文件，也不能覆盖。
		if problem == "" && os.Link(temp, t.Path) != nil {
			problem = "目标已存在或目录不支持硬链接，请更换目录"
		}
		row.State, row.Problem = "已完成", problem
		if problem != "" {
			row.State = "失败"
		}
	}
	if q.save() != nil {
		q.warning = "无法保存任务进度，已停止调度，请检查磁盘"
	}
	c.schedule(q)
}
