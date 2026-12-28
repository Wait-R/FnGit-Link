package link

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// No target address travels across the tunnel. Only a label and a stable ID
// are advertised to other desktops belonging to this NAS account.
type Listing struct {
	ID, Name string
}
type Directory struct {
	UID, Profile string
	Services     []Listing
}

const MaxForwards = 64

func ValidLabel(s string) bool {
	return strings.TrimSpace(s) == s && s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 48 && strings.IndexFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.In(c, unicode.Cf) }) < 0
}
func ForwardPath(path string) (string, string) {
	id, tail, _ := strings.Cut(strings.TrimPrefix(path, "/f/"), "/")
	return id, "/" + tail
}
