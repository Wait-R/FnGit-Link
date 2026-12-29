package gateway

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 只读取 Git 的机器可读状态标记。不要把 Git 输出、远程地址或响应正文写入运行记录。
func (g *Gateway) gitFailure(ctx context.Context, dir string, r *gitHubRemote, verb, output string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if verb == "push" {
		for line := range strings.SplitSeq(output, "\n") {
			if !strings.HasPrefix(line, "!\t") {
				continue
			}
			_, summary, ok := strings.Cut(line[2:], "\t")
			if !ok {
				continue
			}
			if strings.HasPrefix(summary, "[rejected]") && (strings.Contains(summary, "(fetch first)") || strings.Contains(summary, "(non-fast-forward)")) {
				return temporary("GitHub 分支已变化，重试前将重新读取两端")
			}
			if strings.HasPrefix(summary, "[remote rejected]") || strings.HasPrefix(summary, "[rejected]") {
				return errors.New("GitHub 拒绝更新引用，请检查写入权限、分支保护或大文件")
			}
		}
	}
	// 推送丢失回执时远端可能已经落盘。确认授权和限流状态，然后交给下一轮重新读取。
	// 此时 Git 已退出。只读诊断不应再沿用大文件传输的等待时间。
	g.syncStep(dir, "核对 GitHub 授权和限流")
	probe, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := r.send(probe, "GET", r.api, "", "application/vnd.github+json", nil, 0, true)
	if err != nil {
		if err == context.DeadlineExceeded && ctx.Err() == nil {
			if verb == "push" {
				return temporary("未能确认 GitHub 推送结果，授权核对超时")
			}
			return temporary("读取 GitHub 失败，授权核对超时")
		}
		return err
	}
	res.Body.Close()
	if verb == "push" {
		return temporary("未能确认 GitHub 推送结果，请检查网络和写入权限，重试前将重新读取两端")
	}
	return temporary("读取 GitHub 失败，请检查网络和对象格式")
}

// Keep the two tracking namespaces outside the served Git repository.
// Only the explicitly selected heads and tags can ever be published.
func (g *Gateway) syncProject(ctx context.Context, uid, name, dir string, r *gitHubRemote, c *syncConfig) error {
	m, err := readInfo(dir)
	if err != nil || (m.ObjectFormat != "sha1" && m.ObjectFormat != "sha256") {
		return errors.New("本地 Git 对象格式无效")
	}
	work := filepath.Join(g.root, ".sync", uid, name+".git")
	if os.MkdirAll(work, 0700) != nil {
		return errors.New("无法创建同步缓存")
	}
	if _, e := os.Stat(filepath.Join(work, "HEAD")); os.IsNotExist(e) {
		if _, e = g.gitLocal(ctx, work, "init", "--bare", "--object-format="+m.ObjectFormat); e != nil {
			return errors.New("无法初始化同步缓存")
		}
	}
	exchange := func(side, verb string, args ...string) error {
		var env []string
		if side == "nas" {
			if verb == "push" {
				g.syncStep(dir, "更新飞牛分支和标签")
			} else {
				g.syncStep(dir, "读取飞牛分支和标签")
			}
		} else if verb == "push" {
			g.syncStep(dir, "推送 GitHub 分支和标签")
		} else {
			g.syncStep(dir, "读取 GitHub 分支和标签")
		}
		repo, allowed := r.gitURL, "https"
		if side == "nas" {
			defer g.lockRepo(uid, name, verb == "push")()
			m, e := readInfo(dir)
			if e != nil || m.State != "active" {
				return errors.New("本地仓库不可写")
			}
			repo = dir
		}
		if side == "nas" || r.local {
			allowed = "file"
			repo = filepath.ToSlash(repo)
		} else {
			auth := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + r.token))
			// 持续无进展时交还调度器重试，避免大仓库正在传输时按总时长截断单次 Git 请求。
			env = []string{
				"GIT_HTTP_LOW_SPEED_LIMIT=1", "GIT_HTTP_LOW_SPEED_TIME=90",
				"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader",
				"GIT_CONFIG_VALUE_0=Authorization: Basic " + auth,
			}
		}
		cmd := []string{"-c", "protocol." + allowed + ".allow=always", verb}
		if verb == "fetch" {
			cmd = append(cmd, "--prune", "--no-tags", "--no-write-fetch-head", repo, "+refs/heads/*:refs/"+side+"/heads/*", "+refs/tags/*:refs/"+side+"/tags/*")
		} else {
			cmd = append(cmd, "--porcelain", repo)
			cmd = append(cmd, args...)
		}
		out, e := g.gitRun(ctx, work, env, "", cmd...)
		if e != nil && side == "hub" && !r.local {
			return g.gitFailure(ctx, dir, r, verb, out)
		}
		return e
	}
	if exchange("nas", "fetch") != nil {
		return errors.New("读取飞牛仓库失败")
	}
	if err := exchange("hub", "fetch"); err != nil {
		if !r.local {
			return err
		}
		return errors.New("读取 GitHub 失败，请检查仓库名称、网络、令牌和对象格式")
	}
	g.syncStep(dir, "比对分支和标签")
	raw, e := g.gitLocal(ctx, work, "for-each-ref", "--format=%(objectname) %(refname)", "refs/nas", "refs/hub")
	if e != nil {
		return errors.New("无法枚举同步分支和标签")
	}
	both := map[string][2]string{}
	for _, l := range strings.Split(raw, "\n") {
		if l == "" {
			continue
		}
		oid, ref, _ := strings.Cut(l, " ")
		side, key, ok := strings.Cut(strings.TrimPrefix(ref, "refs/"), "/")
		if !ok || !revisionID.MatchString(oid) || (!strings.HasPrefix(key, "heads/") && !strings.HasPrefix(key, "tags/")) {
			return errors.New("同步引用无效")
		}
		v := both[key]
		if side == "nas" {
			v[0] = oid
		} else {
			v[1] = oid
		}
		both[key] = v
	}
	for key := range c.Refs {
		if _, ok := both[key]; !ok {
			delete(c.Refs, key)
		}
	}
	keys := make([]string, 0, len(both))
	for key := range both {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var problems []string
	tagConflict := false
	for _, key := range keys {
		if ctx.Err() != nil {
			return errors.New("同步超时或已取消")
		}
		p := both[key]
		left, right, old := p[0], p[1], c.Refs[key]
		syncOne := func() error {
			if left == right && old == left {
				return nil
			}
			tag := strings.HasPrefix(key, "tags/")
			g.syncStep(dir, "比对分支和标签")
			if left != right && old != "" {
				if left == "" || right == "" {
					return errors.New("一端已删除，未自动恢复或删除另一端")
				}
				if !tag {
					for _, v := range p {
						if _, err := g.gitLocal(ctx, work, "merge-base", "--is-ancestor", old, v); err != nil {
							return errors.New("检测到历史改写，请手动核对")
						}
					}
				}
			}
			tip := left
			if tip == "" {
				tip = right
			} else if right != "" && left != right {
				if tag {
					return errors.New("同名标签指向不同对象")
				}
				var e error
				tip, e = g.mergeObjects(ctx, work, left, right, "Merge GitHub changes into "+strings.TrimPrefix(key, "heads/"))
				if e != nil {
					return e
				}
			}
			if m.Protected && key == "heads/"+m.Default && tip != left {
				return errors.New("默认分支受保护，请通过飞牛 PR 审批和合并")
			}
			g.syncStep(dir, "核对并传输 Git LFS 对象")
			if e := g.syncLargeFiles(ctx, r, dir, work, tip, old, right); e != nil {
				return e
			}
			// Normal pushes only. The receiving Git service checks concurrent updates
			// and its own branch protection. Never delete or force-push a destination.
			spec := tip + ":refs/" + key
			if right != tip {
				if err := exchange("hub", "push", spec); err != nil {
					if r.local {
						return errors.New("写入测试仓库失败")
					}
					return err
				}
				if c.run != nil {
					c.run.Sent++
				}
			}
			if left != tip && exchange("nas", "push", spec) != nil {
				return errors.New("本地分支在同步中变化或写入失败，将重新检查")
			}
			if c.run != nil {
				if left != tip {
					c.run.Received++
				}
				if left != "" && right != "" && tip != left && tip != right {
					c.run.Merged++
				}
			}
			c.Refs[key] = tip
			return nil
		}
		if err := syncOne(); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if c.run != nil {
				c.run.Failed++
				if len(c.run.Failures) < 10 {
					c.run.Failures = append(c.run.Failures, syncFailure{Ref: key, NAS: left, Hub: right, Message: err.Error()})
				}
			}
			if hubInterrupted(err) {
				return err
			}
			if strings.HasPrefix(key, "tags/") {
				tagConflict = true
			}
			problems = append(problems, key+" "+err.Error())
		}
	}
	if len(problems) > 0 {
		problems = []string{fmt.Sprintf("%d 个引用需处理，%s", len(problems), strings.Join(problems[:min(3, len(problems))], "；"))}
	}
	if !c.SkipTickets {
		g.syncStep(dir, "同步 Issue、PR 和评论")
		if e := g.syncTickets(ctx, uid, name, dir, r, c); e != nil {
			if hubInterrupted(e) {
				return e
			}
			problems = append(problems, e.Error())
		}
	}
	if !tagConflict && !c.SkipReleases {
		g.syncStep(dir, "同步 Release 和附件")
		if e := g.syncReleases(ctx, uid, name, dir, r, c); e != nil {
			if hubInterrupted(e) {
				return e
			}
			problems = append(problems, e.Error())
		}
	} else if !c.SkipReleases {
		problems = append(problems, "标签冲突期间暂停同步发布版本")
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "；"))
	}
	return nil
}
