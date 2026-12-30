package bot

import (
	"sync"
	"time"

	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// What is kept in memory only, for an hour: the last file of a talk, so that a
// follow-up can read it, and the last question that failed, for its retry
// button. None of it is stored or logged.
const (
	memoFor = time.Hour
	memoMax = 100
)

type kept struct {
	at     time.Time
	file   *tools.File
	failed *request
	// editing is the learned fact the next message puts right.
	editing int64
}

type memo struct {
	mu sync.Mutex
	m  map[store.Talk]kept
}

func newMemo() *memo { return &memo{m: map[store.Talk]kept{}} }

func (m *memo) change(t store.Talk, now time.Time, f func(*kept)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range m.m {
		if now.Sub(v.at) > memoFor {
			delete(m.m, k)
		}
	}
	for k := range m.m {
		if len(m.m) < memoMax {
			break
		}
		delete(m.m, k)
	}
	v := m.m[t]
	f(&v)
	v.at = now
	m.m[t] = v
}

func (m *memo) get(t store.Talk, now time.Time) kept {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.m[t]
	if !ok || now.Sub(v.at) > memoFor {
		return kept{}
	}
	return v
}

func (m *memo) drop(t store.Talk) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, t)
}
