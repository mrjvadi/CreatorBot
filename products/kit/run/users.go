package run

import (
	"context"
	"sync"
	"time"
)

// usersEvery is how long a count is reused, and how long a failed one is left
// alone.
const usersEvery = time.Minute

// UserCount is the number of this instance's users as /healthz reports it. The
// zero value reports nothing. The count is taken in the background, so a slow
// database never delays a health probe.
type UserCount struct {
	mu      sync.Mutex
	count   func(context.Context) (int, error)
	value   *int
	at      time.Time
	running bool
	now     func() time.Time // nil: time.Now
}

// Set names where the count comes from. count must count this instance's
// users only.
func (u *UserCount) Set(count func(context.Context) (int, error)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.count = count
}

// Value is the last count, nil while it is unknown. A stale one is renewed for
// the next call; that count outlives ctx.
func (u *UserCount) Value(ctx context.Context) *int {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now
	if u.now != nil {
		now = u.now
	}
	if u.count != nil && !u.running && now().Sub(u.at) >= usersEvery {
		u.running, u.at = true, now()
		go u.refresh(context.WithoutCancel(ctx), u.count)
	}
	return u.value
}

func (u *UserCount) refresh(ctx context.Context, count func(context.Context) (int, error)) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	n, err := count(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.running, u.value = false, nil
	if err == nil {
		u.value = &n
	}
}
