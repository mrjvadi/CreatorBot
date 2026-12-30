package tg

import (
	"context"
	"errors"
	"time"
)

// Poller is the part of Client that Poll needs.
type Poller interface {
	GetUpdatesFor(ctx context.Context, offset int64, timeout time.Duration, allowed []string) ([]Update, error)
}

// PollConfig drives Poll.
type PollConfig struct {
	Source  Poller
	Allowed []string
	// Timeout is the long-poll wait; zero means 30s.
	Timeout time.Duration
	// Handle gets each update in order. A returned error goes to OnError and
	// the update is dropped: Telegram would resend it forever otherwise.
	Handle func(context.Context, Update) error
	// OnError is told about every failure that Poll survives (nil: ignored).
	OnError func(error)
	// MinBackoff and MaxBackoff bound the pause after a failed call
	// (defaults 1s and 30s). Wait replaces the sleep in tests.
	MinBackoff, MaxBackoff time.Duration
	Wait                   func(context.Context, time.Duration) bool
}

// ErrTokenRejected is what Poll returns on a 401: restarting will not help.
var ErrTokenRejected = errors.New("tg: telegram rejected the bot token")

// Poll long-polls getUpdates until ctx ends (nil) or the token is rejected
// (ErrTokenRejected). It moves the offset past every update handled, waits out
// a 429 as Telegram asked, and backs off on any other failure. Errors never
// carry the token (see Client.call).
func Poll(ctx context.Context, c PollConfig) error {
	c.defaults()
	var offset int64
	backoff := c.MinBackoff
	for ctx.Err() == nil {
		ups, err := c.Source.GetUpdatesFor(ctx, offset, c.Timeout, c.Allowed)
		if err != nil {
			if ctx.Err() != nil {
				return nil //nolint:nilerr // shutting down is not a failure
			}
			wait, fatal := c.failure(err, backoff)
			if fatal {
				return ErrTokenRejected
			}
			backoff = min(backoff*2, c.MaxBackoff)
			if !c.Wait(ctx, wait) {
				return nil
			}
			continue
		}
		backoff = c.MinBackoff
		for _, u := range ups {
			offset = max(offset, u.UpdateID+1)
			if err := c.Handle(ctx, u); err != nil && c.OnError != nil {
				c.OnError(err)
			}
		}
	}
	return nil
}

func (c *PollConfig) defaults() {
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	if c.MinBackoff <= 0 {
		c.MinBackoff = time.Second
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = 30 * time.Second
	}
	if c.Wait == nil {
		c.Wait = sleepCtx
	}
}

func (c *PollConfig) failure(err error, backoff time.Duration) (wait time.Duration, fatal bool) {
	if c.OnError != nil {
		c.OnError(err)
	}
	var api *APIError
	if errors.As(err, &api) {
		switch {
		case api.Code == 401:
			return 0, true
		case api.IsTooManyRequests():
			return max(api.RetryAfter, c.MinBackoff), false
		}
	}
	return backoff, false
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
