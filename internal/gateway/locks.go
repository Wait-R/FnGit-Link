package gateway

import (
	"strings"
	"sync"
)

// References include goroutines waiting to acquire rw. Remove unused keys so
// missing repositories don't accumulate entries in long-running NAS processes.
type lockTable struct {
	mu      sync.Mutex
	entries map[string]*resourceLock
}
type resourceLock struct {
	rw    sync.RWMutex
	users int
}

func (t *lockTable) take(key string, write, try bool) func() {
	t.mu.Lock()
	if t.entries == nil {
		t.entries = make(map[string]*resourceLock)
	}
	l := t.entries[key]
	if l == nil {
		l = &resourceLock{}
		t.entries[key] = l
	}
	l.users++
	t.mu.Unlock()
	drop := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		l.users--
		if l.users == 0 {
			delete(t.entries, key)
		}
	}
	if write {
		l.rw.Lock()
	} else if try {
		if !l.rw.TryRLock() {
			drop()
			return nil
		}
	} else {
		l.rw.RLock()
	}
	return func() {
		if write {
			l.rw.Unlock()
		} else {
			l.rw.RUnlock()
		}
		drop()
	}
}

func repoKey(uid, name string) string { return "git/" + uid + "/" + strings.ToLower(name) }
func (g *Gateway) lockRepo(uid, name string, write bool) func() {
	return g.locks.take(repoKey(uid, name), write, false)
}
