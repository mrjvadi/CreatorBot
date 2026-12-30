package run

import (
	"context"
	"sync"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// Loops owns the background goroutines of a process: whoever starts one here
// is waited for at shutdown.
type Loops struct{ wg sync.WaitGroup }

// Go runs f in its own goroutine.
func (l *Loops) Go(f func()) {
	l.wg.Add(1)
	go func() { defer l.wg.Done(); f() }()
}

// Wait blocks until every loop returned, or grace passed. It reports whether
// they all returned.
func (l *Loops) Wait(grace time.Duration) bool {
	done := make(chan struct{})
	go func() { l.wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(grace):
		return false
	}
}

// StopGrace is how long a process may take to stop: the platform's
// StopGraceSeconds minus two seconds to close what the loops used.
func StopGrace() time.Duration { return time.Duration(productv1.StopGraceSeconds-2) * time.Second }

// Every calls f at once and then every interval until ctx ends.
func Every(ctx context.Context, interval time.Duration, f func(context.Context)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		f(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// EveryAfter calls f every interval until ctx ends, but not at once: for work
// that would only repeat what the events of the last minutes already told.
func EveryAfter(ctx context.Context, interval time.Duration, f func(context.Context)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f(ctx)
		}
	}
}
