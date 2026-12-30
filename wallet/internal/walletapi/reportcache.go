package walletapi

import (
	"context"
	"sync"
	"time"
)

// reportCache keeps the sums of the finance pages, which read the whole
// ledger. A value younger than ttl is served as is. An older one, up to
// reportStale times ttl, is still served while one request refreshes it in the
// background. A computation is never cancelled by the caller who started it,
// so a slow first answer is there for the next one.
type reportCache[K comparable, V any] struct {
	ttl time.Duration // 0: no caching

	mu    sync.Mutex
	items map[K]*report[V]
}

type report[V any] struct {
	done  chan struct{} // closed when the computation in flight ends; nil when none
	value V
	err   error
	at    time.Time // of value; zero until there is one
}

const (
	reportStale   = 60 // the page shows when a sum was made
	reportKeys    = 64 // custom ranges and searches: beyond this, start over
	reportTimeout = time.Minute
)

func (c *reportCache[K, V]) get(ctx context.Context, clock Clock, key K, compute func(context.Context) (V, error)) (V, error) {
	if c.ttl <= 0 {
		return compute(ctx)
	}
	c.mu.Lock()
	e := c.items[key]
	if e == nil {
		if c.items == nil || len(c.items) >= reportKeys {
			c.items = map[K]*report[V]{}
		}
		e = &report[V]{}
		c.items[key] = e
	}
	age := clock.Now().Sub(e.at)
	have := !e.at.IsZero() && age < c.ttl*reportStale
	if (!have || age >= c.ttl) && e.done == nil {
		done := make(chan struct{})
		e.done = done
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reportTimeout)
			defer cancel()
			v, err := compute(ctx)
			c.mu.Lock()
			defer c.mu.Unlock()
			e.err, e.done = err, nil
			if err == nil {
				e.value, e.at = v, clock.Now()
			}
			close(done)
		}()
	}
	if have {
		defer c.mu.Unlock()
		return e.value, nil
	}
	done := e.done
	c.mu.Unlock()

	var zero V
	select {
	case <-done:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.err != nil {
		return zero, e.err
	}
	return e.value, nil
}
