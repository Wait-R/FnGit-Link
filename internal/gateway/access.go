package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"fngitlink/internal/link"
)

func readJSON(dir, name string, v any) error {
	f, err := os.Open(filepath.Join(dir, name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 64<<20))
	if err = dec.Decode(v); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid data")
	}
	return nil
}

const aclFile = "fngit-access.json"

func members(dir string) (map[string]string, error) {
	roles := map[string]string{}
	err := readJSON(dir, aclFile, &roles)
	if roles == nil {
		return nil, errors.New("invalid members")
	}
	return roles, err
}
func roleFor(dir, owner, uid string) string {
	if uid == owner {
		return "owner"
	}
	roles, err := members(dir)
	if err != nil {
		return ""
	}
	switch roles[uid] {
	case "read", "discuss", "write":
		return roles[uid]
	}
	return ""
}

func scope(r *http.Request, uid string) string {
	owner := r.URL.Query().Get("owner")
	if owner == "" {
		return uid
	}
	if !uidPattern.MatchString(owner) {
		return ""
	}
	return owner
}
func manageMember(w http.ResponseWriter, dir, owner string, c command) {
	if !uidPattern.MatchString(c.User) || c.User == owner || (c.Role != "read" && c.Role != "write" && c.Role != "discuss" && c.Role != "remove") {
		problem(w, 400, "请填写另一位 NAS 用户的数字 UID 和权限")
		return
	}
	roles, e := members(dir)
	if e != nil {
		problem(w, 500, "协作者记录不可用")
		return
	}
	if c.Confirm != "" {
		previous := roles[c.User]
		if previous == "" {
			previous = "none"
		}
		if c.Confirm != previous {
			problem(w, 409, "协作者权限已发生变化，请刷新设置后再操作")
			return
		}
	}
	if c.Role == "remove" {
		delete(roles, c.User)
	} else {
		roles[c.User] = c.Role
	}
	if len(roles) > 256 || saveJSON(dir, aclFile, roles) != nil {
		problem(w, 409, "协作者过多或保存失败")
		return
	}
	jsonReply(w, map[string]string{"Name": c.Name})
}

// Return only repositories shared explicitly with this authenticated UID.
// An account name is never used as a filesystem path.
func (g *Gateway) shared(uid string) []card {
	users, _ := os.ReadDir(g.root)
	var rows []card
	for _, u := range users {
		owner := u.Name()
		if !u.IsDir() || !uidPattern.MatchString(owner) || owner == uid {
			continue
		}
		home := filepath.Join(g.root, owner)
		dirs, _ := os.ReadDir(home)
		for _, d := range dirs {
			n := strings.TrimSuffix(d.Name(), ".git")
			if !d.IsDir() || n == d.Name() || !link.ValidName(n) {
				continue
			}
			path := filepath.Join(home, d.Name())
			role := roleFor(path, owner, uid)
			if role == "" {
				continue
			}
			m, e := readInfo(path)
			if e != nil || m.State == "trash" {
				continue
			}
			m.Starred = false
			rows = append(rows, card{repoInfo: m, Owner: owner, Role: role, Updated: m.Created, Shared: true})
		}
	}
	return rows
}

func canPush(role string) bool { return role == "owner" || role == "write" }

// A discussion grant permits issue triage by its author. It never confers
// Git/LFS write access, PR creation or approval, or administrative rights.
func allowedAction(role string, c command) bool {
	if role == "owner" {
		return true
	}
	if c.Action == "leave" {
		return role != ""
	}
	switch role {
	case "write":
		switch c.Action {
		case "branch", "ticket", "comment", "state", "merge", "approve", "classify", "editTicket":
			return true
		}
	case "discuss":
		switch c.Action {
		case "ticket":
			return c.Kind == "issues"
		case "comment", "state", "editTicket":
			return true // ownership checks happen after lookup
		}
	}
	return false
}
