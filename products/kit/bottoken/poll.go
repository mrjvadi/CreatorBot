package bottoken

import (
	"context"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Poll runs serve with client holding the current token, and again with each
// new one. There is one serve at a time: the old one has returned before the
// client gets the new token, so a token has one poller. serve ends when its
// context does.
func (f *Follower) Poll(ctx context.Context, client *tg.Client, serve func(context.Context) error) error {
	changed := make(chan struct{}, 1)
	wctx, stopWatch := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		f.Watch(wctx, func(Token) {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	defer func() { stopWatch(); <-watched }()
	for ctx.Err() == nil {
		if f.Current().Value == "" {
			select { // no token yet: the first one saved starts the bot
			case <-changed:
			case <-ctx.Done():
			}
			continue
		}
		if err := client.SetToken(f.Current().Value); err != nil {
			return err
		}
		again, err := f.session(ctx, changed, serve)
		if !again {
			return err
		}
	}
	return nil
}

// session runs serve once. again is true when a new token is waiting.
func (f *Follower) session(ctx context.Context, changed <-chan struct{}, serve func(context.Context) error) (again bool, err error) {
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- serve(sctx) }()
	select {
	case <-changed:
		stop()
		<-done
		return true, nil
	case err = <-done:
	}
	if !Rejected(err) {
		return false, err
	}
	// Revoked before the new one was saved: the operator is on the way.
	f.c.Log.Error("telegram rejected the running token; waiting for a new one", "err", err)
	f.mu.Lock()
	f.revoked = true
	f.mu.Unlock()
	select {
	case <-changed:
		return true, nil
	case <-ctx.Done():
		return false, nil
	case <-time.After(f.c.Grace):
		return false, err
	}
}

// Keep holds client on the current token, for a service that only sends.
// after, if set, is told each change; with no token left the client keeps the
// old one and after decides. It returns when ctx ends.
func (f *Follower) Keep(ctx context.Context, client *tg.Client, after func(Token)) {
	apply := func(t Token) {
		if t.Value != "" {
			if err := client.SetToken(t.Value); err != nil {
				f.c.Log.Error("the new token is not usable", "err", err)
				return
			}
		}
		if after != nil {
			after(t)
		}
	}
	apply(f.Current())
	f.Watch(ctx, apply)
}
