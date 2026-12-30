package store

import (
	"sync"
	"time"

	"github.com/mrjvadi/nilagent/internal/learned"
)

// The in-process copy of what was recalled lately. One process writes the
// table, so a write empties it.
const (
	memoSize = 500
	memoAge  = 10 * time.Minute
)

type remembered struct {
	entry  learned.Entry
	phrase string
	until  time.Time
}

type memo struct {
	mu   sync.Mutex
	seen map[string]remembered
}

func (m *memo) get(key string, now time.Time) (remembered, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.seen[key]
	if !ok || now.After(r.until) || !r.entry.Expires.IsZero() && !now.Before(r.entry.Expires) {
		return remembered{}, false
	}
	return r, true
}

func (m *memo) put(key string, r remembered, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil || len(m.seen) >= memoSize {
		m.seen = map[string]remembered{}
	}
	r.until = now.Add(memoAge)
	m.seen[key] = r
}

func (m *memo) clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen = nil
}
