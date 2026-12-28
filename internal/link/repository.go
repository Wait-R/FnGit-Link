package link

import (
	"regexp"
	"strings"
)

var slugPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")
var dosDevice = regexp.MustCompile("(?i)^(con|nul|prn|aux|com[1-9]|lpt[1-9])$")

func ValidName(s string) bool {
	base, _, _ := strings.Cut(s, ".")
	return slugPattern.MatchString(s) && !strings.Contains(s, "..") && !strings.HasSuffix(s, ".") && !strings.HasSuffix(strings.ToLower(s), ".git") && !dosDevice.MatchString(base)
}

// Only the legacy probe has an unscoped URL. New URLs carry the fnOS UID so
// accidentally signing in as a different user cannot silently redirect a push.
var gitRoute = regexp.MustCompile("^/git/([1-9][0-9]{0,9})/([^/]+)\\.git(/info/refs|/git-upload-pack|/git-receive-pack|/info/lfs/objects/(?:batch|[a-f0-9]{64}(?:/verify)?)|/info/lfs/locks/verify)$")

func GitPath(p string) (owner, name, route string, ok bool) {
	if tail, legacy := strings.CutPrefix(p, Repo); legacy && (tail == "/info/refs" || tail == "/git-upload-pack" || tail == "/git-receive-pack") {
		return "", "probe", tail, true
	}
	m := gitRoute.FindStringSubmatch(p)
	if m == nil || !ValidName(m[2]) {
		return "", "", "", false
	}
	return m[1], m[2], m[3], true
}
