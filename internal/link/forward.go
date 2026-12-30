package link

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// No target address travels across the tunnel. Only a label and a stable ID
// are advertised to other desktops belonging to this NAS account.
type Listing struct {
	ID, Name string
	Device   string `json:",omitempty"`
	NAS      bool   `json:",omitempty"`
	TCP      bool   `json:",omitempty"`
	SharedBy string `json:",omitempty"`
}

const GatewayBase = "/app/fngateway"
const GatewayPort = 19560

type Device struct {
	Name, Transport string
	Local           bool
	Services        int
}

func ValidAlias(name string) bool {
	return name == "" || ValidLabel(name) && utf8.RuneCountInString(name) <= 24
}

type Permission struct{ ID, Source, Name, Recipient, User string }

type Directory struct {
	Username     string
	Outgoing     []Permission
	UID, Profile string
	Services     []Listing
	Devices      []Device
}

const MaxForwards = 64

func ValidLabel(s string) bool {
	return strings.TrimSpace(s) == s && s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 48 && strings.IndexFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.In(c, unicode.Cf) }) < 0
}
func ForwardPath(path string) (string, string) {
	if strings.HasPrefix(path, "/web/") || strings.HasPrefix(path, "/tcp/") {
		path = path[5:]
	} else {
		path = strings.TrimPrefix(path, "/f/")
	}
	id, tail, _ := strings.Cut(path, "/")
	return id, "/" + tail
}

// 以本机服务为基准解析相对跳转。只改写同一 HTTP 服务，不跟随重定向。
func serviceLocation(header http.Header, base *url.URL, mount string) {
	location := header.Get("Location")
	if location == "" {
		return
	}
	dest, err := base.Parse(location)
	if err != nil || dest.Scheme != base.Scheme || dest.User != nil || dest.Opaque != "" {
		return
	}
	if dest.Host != base.Host && !strings.EqualFold(dest.Host, "localhost:"+base.Port()) {
		return
	}
	dest.Scheme, dest.Host = "", ""
	dest.RawPath = mount + dest.EscapedPath()
	dest.Path = mount + dest.Path
	header.Set("Location", dest.String())
}
