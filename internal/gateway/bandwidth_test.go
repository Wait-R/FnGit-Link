package gateway

import (
	"fngitlink/internal/link"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBandwidthAdmin(t *testing.T) {
	root := t.TempDir()
	g := NewEmbedded(root)
	change := func(admin, origin, body string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", link.Base+"/v1/bandwidth", strings.NewReader(body))
		r.Header.Set("X-Trim-Userid", "1000")
		r.Header.Set("X-Trim-Isadmin", admin)
		r.Header.Set("X-FnGit-Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("返回 %d", w.Code)
		}
	}
	change("false", "https://test.invalid", `{"Rate":160}`, 403)
	change("true", "", `{"Rate":160}`, 403)
	for _, v := range []string{`{}`, `{"Rate":-1}`, `{"Rate":1}`, `{"Rate":123}{}`} {
		change("true", "https://test.invalid", v, 400)
	}
	change("true", "https://test.invalid", `{"Rate":160}`, 200)
	if g.pace.Rate() != 160 || NewEmbedded(root).pace.Rate() != 160 {
		t.Fatal("全站设置未持久化")
	}
	change("true", "https://test.invalid", `{"Rate":0}`, 200)
	if g.pace.Rate() != 0 {
		t.Fatal("未解除限制")
	}
}
