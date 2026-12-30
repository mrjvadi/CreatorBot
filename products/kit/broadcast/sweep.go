package broadcast

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Deletions is what a Sweeper reads and marks; *Feed is one.
type Deletions interface {
	PendingBroadcastDeletes(ctx context.Context, limit int) ([]PendingDelete, error)
	MarkBroadcastMessageDeleted(ctx context.Context, broadcastID, telegramID, messageID int64) error
}

// Sweeper deletes broadcast messages whose time has come: the ones on a timer
// and those of a broadcast an admin asked to delete. Store and Delete are
// required.
type Sweeper struct {
	Store  Deletions
	Delete func(ctx context.Context, chat, message int64) error
	// Limited is told of a 429.
	Limited func(ctx context.Context, after time.Duration)
	Sleep   func(ctx context.Context, d time.Duration)
	Slack   time.Duration
	Log     *slog.Logger
}

const (
	sweepBatches = 2
	sweepBatch   = 100
)

// Sweep does one pass: at most two batches, paced, so a large delete-now
// neither floods Telegram nor starves the rest of the bot.
func (s Sweeper) Sweep(ctx context.Context) {
	if s.Sleep == nil {
		s.Sleep = sleep
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	for batch := 0; batch < sweepBatches && ctx.Err() == nil; batch++ {
		due, err := s.Store.PendingBroadcastDeletes(ctx, sweepBatch)
		if err != nil {
			s.Log.Warn("pending broadcast deletes", "err", err)
			return
		}
		if len(due) == 0 || !s.delete(ctx, due) {
			return
		}
	}
}

// delete removes a batch; false means stop for this pass.
func (s Sweeper) delete(ctx context.Context, due []PendingDelete) bool {
	for _, p := range due {
		if ctx.Err() != nil {
			return false
		}
		if err := s.Delete(ctx, p.TelegramID, p.MessageID); err != nil {
			var api *tg.APIError
			if errors.As(err, &api) && api.IsTooManyRequests() {
				// not deleted: left unmarked for after the wait
				if s.Limited != nil {
					s.Limited(ctx, api.RetryAfter)
				}
				s.Sleep(ctx, api.RetryAfter+s.Slack)
				return false
			}
			// already deleted, too old or the chat is gone: trying again
			// would not change that
			s.Log.Info("broadcast auto-delete", "user", p.TelegramID, "message", p.MessageID, "err", err)
		}
		if err := s.Store.MarkBroadcastMessageDeleted(ctx, p.BroadcastID, p.TelegramID, p.MessageID); err != nil {
			s.Log.Warn("mark broadcast deleted", "err", err)
		}
		s.Sleep(ctx, DefaultPace)
	}
	return true
}
