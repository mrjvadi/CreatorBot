package bot

import (
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/lang"
)

// refreshedAt limits the refresh of one entry for everybody.
type refreshes struct {
	mu sync.Mutex
	m  map[int64]time.Time
}

const freshFor = 5 * time.Minute

// claim is true for one refresh of an entry in freshFor.
func (f *refreshes) claim(id int64, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at, ok := f.m[id]; ok && now.Sub(at) < freshFor {
		return false
	}
	if f.m == nil || len(f.m) >= 5000 {
		f.m = map[int64]time.Time{}
	}
	f.m[id] = now
	return true
}

func freshRecent(v visit, at string) string { return v.words.T("fresh.recent", lang.V{"time": at}) }
