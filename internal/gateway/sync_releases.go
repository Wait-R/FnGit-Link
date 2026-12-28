package gateway

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v6/plumbing"
)

type hubAsset struct {
	ID, Size            int64
	Name, Digest, State string
}
type hubRelease struct {
	ID                int64
	Tag               string `json:"tag_name"`
	Name, Body        string
	Published         time.Time `json:"published_at"`
	Draft, Prerelease bool
	Assets            []hubAsset
}

func (g *Gateway) syncReleases(ctx context.Context, uid, name, dir string, r *gitHubRemote, c *syncConfig) error {
	// Only advance the release baseline once the whole local index is published.
	snapshot := *c
	snapshot.Assets = maps.Clone(c.Assets)
	snapshot.Releases = maps.Clone(c.Releases)
	remote, e := pages[hubRelease](ctx, r, "releases")
	if e != nil {
		return e
	}
	defer g.locks.take("meta/"+dir, true, false)()
	rows, e := releases(dir)
	if e != nil {
		return errors.New("本地版本记录不可读")
	}
	byTag := map[string]hubRelease{}
	for _, v := range remote {
		if v.ID <= 0 || v.Tag == "" || plumbing.NewTagReferenceName(v.Tag).Validate() != nil {
			return errors.New("GitHub 发布记录异常")
		}
		byTag[v.Tag] = v
	}
	local := map[string]int{}
	for i, item := range rows {
		local[item.Tag] = i
	}
	commit := func(tag string) string {
		if c.Refs["tags/"+tag] == "" {
			return ""
		}
		id, e := g.gitLocal(ctx, dir, "rev-parse", "--verify", "refs/tags/"+tag+"^{commit}")
		if e != nil || !revisionID.MatchString(id) {
			return ""
		}
		return id
	}
	for _, v := range remote {
		if v.Draft {
			continue
		}
		if _, ok := local[v.Tag]; !ok {
			id := commit(v.Tag)
			if id == "" {
				return errors.New("发布标签与本地 Git 引用不匹配")
			}
			title := v.Name
			if title == "" {
				title = v.Tag
			}
			rows = append(rows, release{Tag: v.Tag, Title: title, Notes: v.Body, Published: v.Published.Unix(), Commit: id, Prerelease: v.Prerelease})
		}
	}
	if len(rows) > 1000 {
		return errors.New("发布版本达到 1000 条上限")
	}
	for i := range rows {
		t := &rows[i]
		tag := t.Tag
		v, exists := byTag[tag]
		if v.Draft {
			return errors.New("有同名的 GitHub 草稿，未自动发布")
		}
		if current := commit(tag); current == "" || current != t.Commit {
			return errors.New("发布标签已移动或删除，请人工核对")
		}
		path := fmt.Sprintf("releases/%d", v.ID)
		left, old := fingerprint(t.Title, t.Notes), c.Releases[tag]
		if !exists {
			if old != "" {
				return errors.New("GitHub 版本已删除，未自动重新发布")
			}
			if e = r.request(ctx, "POST", "releases", map[string]any{"tag_name": tag, "name": t.Title, "body": t.Notes, "prerelease": t.Prerelease}, &v); e != nil {
				return e
			}
			if v.ID <= 0 || v.Tag != tag {
				return errors.New("GitHub 未返回正确的发布版本")
			}
		} else {
			title := v.Name
			if title == "" {
				title = tag
			}
			t.Prerelease = v.Prerelease
			right := fingerprint(title, v.Body)
			switch {
			case left == right:
			case old == left:
				t.Title = title
				t.Notes = v.Body
				left = right
			case old == right:
				if e = r.request(ctx, "PATCH", path, map[string]string{"name": t.Title, "body": t.Notes}, nil); e != nil {
					return e
				}
			default:
				return errors.New("发布说明两端不一致，已保留各自内容")
			}
		}
		snapshot.Releases[tag] = left
		if e = r.syncAssets(ctx, dir, t, v, &snapshot); e != nil {
			return e
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Published > rows[j].Published })
	if len(rows) > 0 && writeReleases(dir, rows) != nil {
		return errors.New("保存发布记录失败")
	}
	c.Assets, c.Releases = snapshot.Assets, snapshot.Releases
	return nil
}

func (r *gitHubRemote) syncAssets(ctx context.Context, dir string, t *release, v hubRelease, c *syncConfig) error {
	path := fmt.Sprintf("releases/%d/assets", v.ID)
	local := map[string]attachment{}
	for _, a := range t.Assets {
		local[a.Name] = a
	}
	remote := map[string]bool{}
	key := func(name string) string { return t.Tag + "\n" + name }
	if len(v.Assets) > 100 {
		return errors.New("GitHub 版本超过 100 个附件")
	}
	for _, a := range v.Assets {
		if a.State == "starter" {
			return errors.New("GitHub 仍有未完成的附件上传，请在发布页核对后再同步")
		}
		if a.ID <= 0 || !validAsset(a.Name) || a.Size < 0 || a.Size > blobLimit || a.State != "uploaded" {
			return errors.New("GitHub 附件名称、状态或大小不受支持")
		}
		remote[a.Name] = true
		digest := strings.TrimPrefix(a.Digest, "sha256:")
		file, exists := local[a.Name]
		last := c.Assets[key(a.Name)]
		if !exists && last != "" {
			return errors.New("本地已移除附件，保留 GitHub 副本")
		}
		if !exists || digest == "" && last != fmt.Sprintf("%d:%s", a.ID, file.SHA256) {
			res, e := r.send(ctx, "GET", fmt.Sprintf("%s/releases/assets/%d", r.api, a.ID), "", "application/octet-stream", nil, 0, true)
			if e != nil {
				return e
			}
			item, e := saveBlob(dir, "assets", res.Body, digest, a.Size)
			res.Body.Close()
			if e != nil {
				if item.Size < a.Size && item.SHA256 != "" {
					return temporary("GitHub 附件下载中断")
				}
				return errors.New("GitHub 附件下载校验失败")
			}
			digest = item.SHA256
			item.Name = a.Name
			if !exists {
				file = item
				t.Assets = append(t.Assets, item)
			}
		}
		if file.Size != a.Size || digest != "" && file.SHA256 != digest {
			return errors.New("同名附件内容不一致，未覆盖")
		}
		c.Assets[key(a.Name)] = fmt.Sprintf("%d:%s", a.ID, file.SHA256)
	}
	if len(t.Assets) > 100 {
		return errors.New("每个版本最多 100 个附件")
	}
	for _, a := range t.Assets {
		if remote[a.Name] {
			continue
		}
		if c.Assets[key(a.Name)] != "" {
			return errors.New("GitHub 已移除附件，保留本地副本")
		}
		if !objectID.MatchString(a.SHA256) {
			return errors.New("本地附件记录无效")
		}
		f, e := os.Open(blobName(dir, "assets", a.SHA256))
		if e != nil {
			return errors.New("本地附件丢失")
		}
		res, e := r.send(ctx, "POST", r.uploads+"/"+path+"?name="+url.QueryEscape(a.Name), "application/octet-stream", "application/vnd.github+json", f, a.Size, true)
		f.Close()
		if e != nil {
			return e
		}
		var item hubAsset
		if e := decodeHub(res.Body, &item); e != nil {
			return e
		}
		if item.ID <= 0 || item.Name != a.Name || item.Size != a.Size || item.Digest != "" && item.Digest != "sha256:"+a.SHA256 {
			return errors.New("上传后附件名称或摘要发生变化，请检查 GitHub 发布页")
		}
		c.Assets[key(a.Name)] = fmt.Sprintf("%d:%s", item.ID, a.SHA256)
	}
	return nil
}
