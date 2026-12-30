package walletapi

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestReportCache(t *testing.T) {
	clock := &fakeClock{}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock.Set(now)
	c := reportCache[int, int64]{ttl: time.Minute}
	var runs atomic.Int64
	count := func(context.Context) (int64, error) { return runs.Add(1), nil }
	get := func() int64 {
		v, err := c.get(context.Background(), clock, 1, count)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if get() != 1 || get() != 1 {
		t.Fatal("a fresh value is computed once")
	}
	// Past ttl the old value is served and a refresh runs behind it.
	clock.Set(now.Add(2 * time.Minute))
	if get() != 1 {
		t.Fatal("a stale value is served at once")
	}
	for range 200 {
		if get() == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if get() != 2 {
		t.Fatal("the refresh did not land")
	}
	// Too old to show: the caller waits for a new one.
	clock.Set(now.Add(3 * time.Hour))
	if get() != 3 {
		t.Fatal("a very old value was served")
	}
	// A caller who gives up does not stop the computation.
	release := make(chan struct{})
	slow := func(ctx context.Context) (int64, error) { <-release; return 7, ctx.Err() }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.get(ctx, clock, 2, slow); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
	close(release)
	if v, err := c.get(context.Background(), clock, 2, slow); err != nil || v != 7 {
		t.Fatalf("%d %v", v, err)
	}
}
