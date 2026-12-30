// Package updateloop is how every bot reads Telegram: long polling that waits
// out a refusal, and one update handled so that a panic never stops the bot.
package updateloop

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/status"
)

// Timeout is how long one poll waits for an update.
const Timeout = 30 * time.Second

// Loop is one bot's update loop.
type Loop struct {
	// Poll asks Telegram for the updates from offset on.
	Poll func(ctx context.Context, offset int64) ([]tg.Update, error)
	// Handle processes one update.
	Handle func(ctx context.Context, u tg.Update)
	// Status hears about rate limits and errors (may be nil).
	Status *status.Collector
	Log    *slog.Logger // nil: slog.Default()
}

// Run polls until ctx ends. One update at a time, in order.
func (l Loop) Run(ctx context.Context) {
	var offset int64
	for ctx.Err() == nil {
		updates, err := l.Poll(ctx, offset)
		if err != nil {
			l.pollFailed(ctx, err)
			continue
		}
		for _, u := range updates {
			offset = u.UpdateID + 1
			l.Handle(ctx, u)
		}
	}
}

func (l Loop) log() *slog.Logger {
	if l.Log == nil {
		return slog.Default()
	}
	return l.Log
}

// pollFailed waits out a failed poll: as long as Telegram asks after a 429,
// a few seconds otherwise.
func (l Loop) pollFailed(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	wait := 3 * time.Second
	var api *tg.APIError
	if errors.As(err, &api) && api.IsTooManyRequests() {
		wait = api.RetryAfter
		if l.Status != nil {
			l.Status.RateLimited(ctx, api.RetryAfter)
		}
	} else {
		l.log().Warn("getUpdates", "err", err)
		if l.Status != nil {
			l.Status.Error(err)
		}
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// Guard runs handle for one update: counted by the status collector, and a
// panic is logged instead of ending the process.
func Guard(ctx context.Context, s *status.Collector, log *slog.Logger, u tg.Update, handle func()) {
	if s != nil {
		defer s.Begin(ctx)()
	}
	defer func() {
		if r := recover(); r != nil {
			log.Error("panic handling update", "update", u.UpdateID, "panic", r)
		}
	}()
	handle()
}
