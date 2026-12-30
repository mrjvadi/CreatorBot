package membership

import (
	"sync"
	"time"
)

const (
	breakerFailures = 3
	breakerPause    = 30 * time.Second
)

// breaker stops asking a peer that keeps failing, so a dead ممبر never slows
// delivery. After the pause one more failure opens it again at once.
type breaker struct {
	mu        sync.Mutex
	fails     int
	openUntil time.Time
}

func (b *breaker) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !now.Before(b.openUntil)
}

func (b *breaker) fail(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fails++
	if b.fails >= breakerFailures {
		b.openUntil = now.Add(breakerPause)
	}
}

func (b *breaker) ok() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fails, b.openUntil = 0, time.Time{}
}
