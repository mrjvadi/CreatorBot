package bot

import (
	"context"
	"sync"
	"time"
)

const (
	laterTimeout = 2 * time.Minute
	laterAtOnce  = 2
)

// later runs work that nobody waits for: learning, refreshing. It is dropped
// when too much of it is already running.
type later struct {
	wg    sync.WaitGroup
	slots chan struct{}

	mu sync.Mutex
	// forgot counts how often a person erased what was known, so that what was
	// being learned before is not written after.
	forgot map[int64]int
}

func newLater() *later {
	return &later{slots: make(chan struct{}, laterAtOnce), forgot: map[int64]int{}}
}

func (l *later) run(ctx context.Context, f func(context.Context)) {
	select {
	case l.slots <- struct{}{}:
	default:
		return
	}
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer func() { <-l.slots }()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), laterTimeout)
		defer cancel()
		f(ctx)
	}()
}

func (l *later) erased(user int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.forgot[user]++
}

func (l *later) generation(user int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.forgot[user]
}
