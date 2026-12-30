package edgenode

import (
	"context"
	"errors"
	"io/fs"
	"sync"
	"time"
)

// Certificates live on the main server and an edge holds them in memory only.
// So that a bot nobody has visited since the edge started can still be reached
// while the main server is away, the warmer loads the certificates that already
// exist for the confirmed names, and again from time to time for renewed ones.
// How many is bounded by how many names are remembered (inbox).
const (
	warmEvery   = time.Minute
	warmAgain   = 6 * time.Hour
	warmAtOnce  = 4
	warmTimeout = 15 * time.Second
)

type warmer struct {
	names func() []string
	load  func(ctx context.Context, host string) error
	now   func() time.Time

	mu   sync.Mutex
	next map[string]time.Time // not before; absent: now
}

func newWarmer(names func() []string, load func(context.Context, string) error) *warmer {
	return &warmer{names: names, load: load, now: time.Now, next: map[string]time.Time{}}
}

func (w *warmer) run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		w.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// round loads what is due. One name's failure is its own: it is tried again the
// next round, or much later when there is no certificate to load.
func (w *warmer) round(ctx context.Context) {
	now := w.now()
	free := make(chan struct{}, warmAtOnce)
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, host := range w.names() {
		w.mu.Lock()
		wait := now.Before(w.next[host])
		w.mu.Unlock()
		if wait {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case free <- struct{}{}:
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-free }()
			loading, cancel := context.WithTimeout(ctx, warmTimeout)
			defer cancel()
			if err := w.load(loading, host); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return
			}
			w.mu.Lock()
			w.next[host] = now.Add(warmAgain)
			w.mu.Unlock()
		}()
	}
}
