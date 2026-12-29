package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fngitlink/internal/link"
)

const syncFile = "fngit-sync.json"

var githubName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9_.-]{1,100}$")

func validGitHubSlug(s string) bool {
	_, repo, _ := strings.Cut(s, "/")
	return githubName.MatchString(s) && repo != "." && repo != ".." && !strings.HasSuffix(strings.ToLower(repo), ".git")
}

type syncFailure struct {
	Ref, NAS, Hub, Message string
}
type syncRun struct {
	Trigger, Status, Detail        string
	Started, Finished              int64
	Sent, Received, Merged, Failed int
	Failures                       []syncFailure
}

type syncConfig struct {
	Attempts                  int
	RetryAt                   int64
	Limited                   bool
	Metadata                  map[int]string
	Conflicts                 []issueConflict
	ReviewCursor              int
	Details, Reviews          bool
	SkipTickets, SkipReleases bool
	Paused                    bool
	History                   []syncRun
	run                       *syncRun
	Enabled                   bool
	Repo, Sealed, Marker      string
	Assets                    map[string]string
	Last, Started             int64
	Status, Detail            string
	Refs                      map[string]string
	Issues                    map[int]string
	Releases                  map[string]string
}
type syncView struct {
	Attempts                       int
	Limited                        bool
	Details, Reviews               bool
	Conflicts                      int
	SkipTickets, SkipReleases      bool
	Paused                         bool
	Next                           int64
	Refs, Issues, Releases, Assets int
	History                        []syncRun
	Enabled                        bool
	Repo, Status, Detail           string
	Last, Started                  int64
}

func loadSync(dir string) (syncConfig, error) {
	c := syncConfig{}
	e := readJSON(dir, syncFile, &c)
	if c.Assets == nil {
		c.Assets = map[string]string{}
	}
	if c.Refs == nil {
		c.Refs = map[string]string{}
	}
	if c.Issues == nil {
		c.Issues = map[int]string{}
	}
	if c.Releases == nil {
		c.Releases = map[string]string{}
	}
	return c, e
}
func syncSummary(dir string) syncView {
	c, e := loadSync(dir)
	if e != nil {
		return syncView{Status: "error", Detail: "无法读取同步配置"}
	}
	v := syncView{Details: c.Details, Reviews: c.Reviews, Conflicts: len(c.Conflicts), SkipTickets: c.SkipTickets, SkipReleases: c.SkipReleases, Enabled: c.Enabled, Paused: c.Paused, Repo: c.Repo, Status: c.Status, Detail: c.Detail, Last: c.Last, Started: c.Started, History: c.History, Refs: len(c.Refs), Issues: len(c.Issues), Releases: len(c.Releases), Assets: len(c.Assets)}
	if c.Enabled && c.Status != "queued" && c.Status != "running" {
		v.Next = c.Started + 300
		if c.RetryAt > 0 {
			v.Next = c.RetryAt
			v.Attempts = c.Attempts
			v.Limited = c.Limited
		}
	}
	if c.Paused && c.Limited && c.RetryAt > time.Now().Unix() {
		v.Limited = true
		v.Next = c.RetryAt
	}
	return v
}
func (g *Gateway) secret(create bool) (cipher.AEAD, error) {
	g.syncKeyMu.Lock()
	defer g.syncKeyMu.Unlock()
	p := filepath.Join(g.root, ".sync-key")
	key, e := os.ReadFile(p)
	if os.IsNotExist(e) && create {
		key = make([]byte, 32)
		if _, e = rand.Read(key); e != nil {
			return nil, e
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		_, e = f.Write(key)
		closeErr := f.Close()
		if e == nil {
			e = closeErr
		}
	}
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func (g *Gateway) configureSync(w http.ResponseWriter, r *http.Request, uid string) {
	if r.Method == "GET" {
		name := r.URL.Query().Get("name")
		if !link.ValidName(name) || scope(r, uid) != uid {
			problem(w, 403, "仅所有者可以查看同步历史")
			return
		}
		dir := filepath.Join(g.root, uid, name+".git")
		if m, e := readInfo(dir); e != nil || m.State == "trash" {
			problem(w, 404, "未找到仓库")
			return
		}
		jsonReply(w, g.syncStatus(dir))
		return
	}
	origin, ok := pageOrigin(r)
	if r.Method != "POST" || !ok || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		problem(w, 403, "请从飞牛仓库设置操作")
		return
	}
	var q struct {
		Action, Name, Repo, Token string
		Details, Reviews          bool
		Number                    int
		Field, Local, Hub, Choice string
		SkipTickets, SkipReleases bool
		Confirm                   bool
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || !link.ValidName(q.Name) || scope(r, uid) != uid {
		problem(w, 400, "同步参数无效")
		return
	}
	dir := filepath.Join(g.root, uid, q.Name+".git")
	if m, e := readInfo(dir); e != nil || m.State == "trash" {
		problem(w, 404, "未找到仓库")
		return
	}
	if q.Action == "now" || q.Action == "enable" {
		if c, err := loadSync(dir); err == nil && c.Enabled && (c.Status == "running" || c.Status == "queued") {
			problem(w, 409, "已有同步任务，请等待完成或暂停同步")
			return
		}
	}
	if q.Action == "disable" || q.Action == "pause" {
		if !q.Confirm {
			problem(w, 400, "请确认停止同步")
			return
		}
		g.cancelRun(dir)
	}
	defer g.locks.take("sync/"+dir, true, false)()
	defer g.lockRepo(uid, q.Name, true)()
	c, e := loadSync(dir)
	if e != nil {
		problem(w, 500, "同步配置不可读")
		return
	}
	m, e := readInfo(dir)
	if e != nil || m.State == "trash" {
		problem(w, 404, "未找到仓库")
		return
	}
	if q.Action != "disable" && (g.gitBin == "" || m.State != "active") {
		problem(w, 409, "当前同步需要可写仓库和系统 Git")
		return
	}
	if c.Limited && c.RetryAt > time.Now().Unix() && (q.Action == "now" || q.Action == "resume" || q.Action == "enable") {
		problem(w, 409, "GitHub 限流中，请等待下次检查时间")
		return
	}
	switch q.Action {
	case "resolve":
		if !q.Confirm {
			problem(w, 400, "请核对冲突版本")
			return
		}
		if e := resolveIssue(dir, &c, q.Number, q.Field, q.Local, q.Hub, q.Choice); e != nil {
			problem(w, 409, e.Error())
			return
		}
		c.Detail = "冲突选择已保存，恢复同步后重新核对"
	case "scope":
		if !q.Confirm || !c.Paused || c.Enabled {
			problem(w, 409, "请暂停后再修改同步范围")
			return
		}
		c.SkipTickets, c.SkipReleases = q.SkipTickets, q.SkipReleases
		c.Details = q.Details && !q.SkipTickets
		c.Reviews = q.Reviews && !q.SkipTickets
		c.Detail = "已更新同步范围，恢复同步后生效"
	case "pause":
		if !c.Enabled {
			problem(w, 409, "同步未启用")
			return
		}
		c.Enabled = false
		c.Paused = true
		c.Status = "paused"
		c.Detail = "已暂停，保留加密凭据和同步历史"
	case "resume":
		if !c.Paused || c.Sealed == "" || !validGitHubSlug(c.Repo) {
			problem(w, 409, "请重新配置同步")
			return
		}
		c.Paused = false
		c.Enabled = true
		c.Status = "queued"
		c.Detail = "已恢复，等待同步"
	case "disable":
		c.Paused = false
		c.Enabled = false
		c.Sealed = ""
		c.Status = "off"
		c.Detail = "已停用并清除保存的凭据"
	case "enable":
		if !strings.HasPrefix(origin, "https://") {
			problem(w, 400, "请在 HTTPS 飞牛页面配置 GitHub 令牌")
			return
		}
		if !q.Confirm || !validGitHubSlug(q.Repo) || strings.ContainsAny(q.Token, "\n\r\t ") || q.Token == "" || len(q.Token) > 512 {
			problem(w, 400, "请核对授权、仓库和 GitHub 令牌")
			return
		}
		if c.Repo != "" && !strings.EqualFold(c.Repo, q.Repo) {
			problem(w, 409, "此仓库已绑定其他 GitHub 项目，为避免混合同步记录，请使用独立仓库")
			return
		}
		box, e := g.secret(true)
		if e != nil {
			problem(w, 500, "无法保存凭据")
			return
		}
		c.Paused = false
		c.SkipTickets, c.SkipReleases = q.SkipTickets, q.SkipReleases
		c.Details = q.Details && !q.SkipTickets
		c.Reviews = q.Reviews && !q.SkipTickets
		c.Repo = q.Repo
		c.Enabled = true
		c.Detail = "等待首次同步"
		c.Status = "queued"
		c.Started = 0
		c.Sealed = base64.StdEncoding.EncodeToString(box.Seal(nil, nil, []byte(q.Token), []byte(uid+"/"+q.Name+"/"+q.Repo)))
	case "now":
		if c.Status == "queued" || c.Status == "running" {
			problem(w, 409, "已有同步任务")
			return
		}
		if !c.Enabled {
			problem(w, 409, "请先启用同步")
			return
		}
		c.Status = "queued"
		c.Detail = "已加入同步队列"
	default:
		problem(w, 400, "操作无效")
		return
	}
	if q.Action == "enable" || q.Action == "resume" || q.Action == "now" || q.Action == "disable" {
		c.RetryAt, c.Attempts, c.Limited = 0, 0, false
	}
	if saveJSON(dir, syncFile, c) != nil {
		problem(w, 500, "保存同步设置失败")
		return
	}
	jsonReply(w, g.syncStatus(dir))
	if c.Enabled {
		go g.runSync(context.Background(), uid, q.Name, true)
	}
}

// 运行中的阶段仅存于内存。不要在每次查询或切换阶段时重写同步配置。
type syncActivity struct {
	cancel context.CancelFunc
	step   string
	lfs    *lfsProgress
}

func (g *Gateway) syncStep(dir, step string) {
	g.syncProgress(dir, step, nil)
}

func (g *Gateway) syncProgress(dir, step string, lfs *lfsProgress) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if active := g.syncRuns[dir]; active != nil {
		active.step, active.lfs = step, lfs
	}
}

func (g *Gateway) syncStatus(dir string) syncView {
	v := syncSummary(dir)
	if v.Status == "running" {
		g.mu.Lock()
		if active := g.syncRuns[dir]; active != nil && active.step != "" {
			step := active.step
			if p := active.lfs; p != nil && p.size > 0 {
				step += fmt.Sprintf(" · 当前对象已读 %d%%", min(100, p.read.Load()*100/p.size))
			}
			v.Detail = fmt.Sprintf("正在%s · 本轮已运行 %d 秒", step, max(int64(0), time.Now().Unix()-v.Started))
		}
		g.mu.Unlock()
	}
	return v
}

func (g *Gateway) cancelRun(dir string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if active := g.syncRuns[dir]; active != nil {
		active.cancel()
	}
}
func (g *Gateway) SyncLoop(ctx context.Context) {
	timer := time.NewTicker(30 * time.Second)
	defer timer.Stop()
	for {
		dirs, _ := os.ReadDir(g.root)
		for _, u := range dirs {
			if !u.IsDir() || !uidPattern.MatchString(u.Name()) {
				continue
			}
			repos, _ := os.ReadDir(filepath.Join(g.root, u.Name()))
			for _, repo := range repos {
				if ctx.Err() != nil {
					return
				}
				name, ok := strings.CutSuffix(repo.Name(), ".git")
				if !ok || !repo.IsDir() || !link.ValidName(name) {
					continue
				}
				path := filepath.Join(g.root, u.Name(), repo.Name())
				g.expireUploads(path)
				if _, e := os.Stat(filepath.Join(path, syncFile)); e != nil {
					continue
				}
				c, e := loadSync(path)
				if e == nil && c.due(time.Now().Unix()) {
					go g.runSync(ctx, u.Name(), name, false)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
func (g *Gateway) runSync(parent context.Context, uid, name string, force bool) {
	dir := filepath.Join(g.root, uid, name+".git")
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	g.mu.Lock()
	if g.syncRuns == nil {
		g.syncRuns = map[string]*syncActivity{}
	}
	if g.syncRuns[dir] != nil {
		g.mu.Unlock()
		return
	}
	g.syncRuns[dir] = &syncActivity{cancel: cancel, step: "准备同步"}
	g.mu.Unlock()
	defer func() { g.mu.Lock(); delete(g.syncRuns, dir); g.mu.Unlock() }()
	select {
	case g.syncSlots <- struct{}{}:
		defer func() { <-g.syncSlots }()
	case <-ctx.Done():
		return
	}
	defer g.locks.take("sync/"+dir, true, false)()
	c, e := loadSync(dir)
	if e != nil || !c.due(time.Now().Unix()) || !validGitHubSlug(c.Repo) || force && c.Status != "queued" {
		return
	}
	trigger := "定时"
	if c.Status == "queued" {
		trigger = "手动"
	} else if c.Status == "running" {
		trigger = "中断恢复"
	} else if c.RetryAt > 0 {
		trigger = "自动重试"
	}
	c.RetryAt, c.Limited = 0, false
	c.Started = time.Now().Unix()
	c.run = &syncRun{Trigger: trigger, Started: c.Started}
	c.Status = "running"
	c.Detail = "正在同步"
	hold := g.lockRepo(uid, name, false)
	m, err := readInfo(dir)
	if err != nil || m.State != "active" || saveJSON(dir, syncFile, c) != nil {
		hold()
		return
	}
	hold()
	run := func() error {
		m, e := readInfo(dir)
		if e != nil || m.State != "active" || g.gitBin == "" {
			return errors.New("仓库已停用，或缺少兼容的系统 Git")
		}
		box, e := g.secret(false)
		if e != nil {
			return &hubFailure{message: "无法读取已保存的凭据，请重新配置 GitHub 令牌", pause: true}
		}
		raw, e := base64.StdEncoding.DecodeString(c.Sealed)
		if e != nil {
			return &hubFailure{message: "无法读取已保存的凭据，请重新配置 GitHub 令牌", pause: true}
		}
		token, e := box.Open(nil, nil, raw, []byte(uid+"/"+name+"/"+c.Repo))
		if e != nil {
			return &hubFailure{message: "无法读取已保存的凭据，请重新配置 GitHub 令牌", pause: true}
		}
		create := g.syncRemote
		if create == nil {
			create = newGitHub
		}
		remote := create(c.Repo, string(token))
		return g.syncProject(ctx, uid, name, dir, remote, &c)
	}
	result := run()
	// 暂停会使正在等待的 HTTP 请求报错。已取消的任务不应再产生网络退避。
	if err := ctx.Err(); err != nil {
		// 已经确认的限流和凭据拒绝仍须生效。
		var failure *hubFailure
		if !errors.As(result, &failure) || !failure.limited && !failure.pause {
			result = err
		}
	}
	c.finishSync(result, time.Now().Unix())
	c.run.Status, c.run.Detail, c.run.Finished = c.Status, c.Detail, c.Last
	c.History = append([]syncRun{*c.run}, c.History[:min(19, len(c.History))]...)
	_ = saveJSON(dir, syncFile, c)
}
