package gateway

import (
	"encoding/json"
	"fngitlink/internal/link"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBridgeBoundaries(t *testing.T) {
	g := New(t.TempDir())
	const origin = "http://nas.example:5666"
	post := func(op, uid, src, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://internal"+link.Base+"/bridge/"+op, nil)
		r.Header.Set("X-Trim-Userid", uid)
		r.Header.Set("Origin", src)
		r.Header.Set("X-FnGit-Origin", origin)
		r.Header.Set("X-FnGit-Channel", key)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	if post("open", "", origin, "").Code != 401 || post("open", "1000", "http://other.example", "").Code != 403 {
		t.Fatal("bad origin or UID admitted")
	}
	makeID := func(op string) string {
		w := post(op, "1000", origin, "")
		var msg struct {
			ID          string
			HostChanged bool
		}
		if json.Unmarshal(w.Body.Bytes(), &msg) != nil || !msg.HostChanged || !keyPattern.MatchString(msg.ID) {
			t.Fatal("bad bridge response")
		}
		return msg.ID
	}
	handshake := func(id, uid, src string) bool {
		r := httptest.NewRequest(http.MethodGet, "http://internal"+link.Base+"/link", nil)
		r.Header.Set("Sec-WebSocket-Protocol", "fngit-v1, "+id)
		r.Header.Set("Origin", src)
		return g.acceptHandshake(r, uid) && r.Host == strings.TrimPrefix(origin, "http://")
	}
	id := makeID("ticket")
	if handshake(id, "2000", origin) || handshake(id, "1000", "http://other.example") || !handshake(id, "1000", origin) || handshake(id, "1000", origin) {
		t.Fatal("WebSocket credential binding or single use failed")
	}
	expired := makeID("ticket")
	g.mu.Lock()
	g.sessions[expired].expires = time.Now().Add(-time.Second)
	g.mu.Unlock()
	if handshake(expired, "1000", origin) {
		t.Fatal("expired ticket accepted")
	}
	key := makeID("open")
	if handshake(key, "1000", origin) || post("close", "2000", origin, key).Code != 403 || post("close", "1000", "http://other.example", key).Code != 403 {
		t.Fatal("HTTP channel not isolated")
	}
	if post("close", "1000", origin, key).Code != 204 || post("recv", "1000", origin, key).Code != 403 {
		t.Fatal("closed HTTP channel remained accessible")
	}
}
