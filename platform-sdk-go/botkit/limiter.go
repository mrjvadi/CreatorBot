package botkit

import (
	"sync"
	"time"
)

// Limiter is a per-user token bucket: burst actions at once, refilled at rate
// per second. It exists so one user hammering a button cannot exhaust the bot;
// it is in-memory and per process, which is the right scope for that.
type Limiter struct {
	mu    sync.Mutex
	rate  float64
	burst float64
	m     map[int64]*bucket
	now   func() time.Time
	last  time.Time // last sweep
}

type bucket struct {
	tokens float64
	at     time.Time
}

// NewLimiter returns a limiter. rate <= 0 or burst < 1 disables it (Allow is
// always true).
func NewLimiter(rate float64, burst int) *Limiter {
	return &Limiter{rate: rate, burst: float64(burst), m: map[int64]*bucket{}, now: time.Now}
}

// Allow spends one token of user's bucket, or reports false.
func (l *Limiter) Allow(user int64) bool {
	if l == nil || l.rate <= 0 || l.burst < 1 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	b := l.m[user]
	if b == nil {
		b = &bucket{tokens: l.burst, at: now}
		l.m[user] = b
	}
	b.tokens += now.Sub(b.at).Seconds() * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweep forgets users whose bucket has been full for a while, so the map does
// not grow with every user ever seen.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.last) < time.Minute {
		return
	}
	l.last = now
	idle := time.Duration(l.burst/l.rate*float64(time.Second)) + time.Minute
	for id, b := range l.m {
		if now.Sub(b.at) > idle {
			delete(l.m, id)
		}
	}
}
