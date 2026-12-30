package upstream

import (
	"fmt"
	"sync"
	"time"
)

const (
	tripAfter = 5
	cooldown  = 30 * time.Second
)

// breaker stops calling a provider that keeps failing. It is per process: each
// replica learns of an outage by itself.
type breaker struct {
	now func() time.Time

	mu    sync.Mutex
	fails map[string]int
	until map[string]time.Time
}

func newBreaker(now func() time.Time) *breaker {
	return &breaker{now: now, fails: map[string]int{}, until: map[string]time.Time{}}
}

func (b *breaker) allow(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.now().Before(b.until[name])
}

func (b *breaker) failed(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fails[name]++
	if b.fails[name] >= tripAfter {
		b.until[name] = b.now().Add(cooldown)
	}
}

func (b *breaker) succeeded(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.fails, name)
	delete(b.until, name)
}

func formatNano(n int64) string { return fmt.Sprintf("%d.%09d", n/1e9, n%1e9) }
