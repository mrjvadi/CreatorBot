package bot

import (
	"context"
	"errors"
	"time"

	"github.com/mrjvadi/products/kit/run"

	"github.com/mrjvadi/nilagent/internal/settings"
)

const (
	remindEvery = 15 * time.Second
	pruneEvery  = time.Hour
)

// remindLoop sends due reminders and prunes old talk. The reminders are rows,
// so they survive a restart.
func (b *Bot) remindLoop(ctx context.Context) {
	var pruned time.Time
	run.Every(ctx, remindEvery, func(ctx context.Context) {
		set, err := b.c.Settings(ctx)
		if err != nil {
			b.c.Log.Warn("settings", "err", err)
			return
		}
		b.Remind(ctx, set)
		b.Brief(ctx, set)
		if now := b.c.Now(); now.Sub(pruned) >= pruneEvery {
			if err := errors.Join(b.c.Store.Prune(ctx, set.Limits.HistoryDays, now), b.c.Store.PruneLearned(ctx, now)); err != nil {
				b.c.Log.Warn("prune", "err", err)
				return
			}
			pruned = now
		}
	})
}

// Remind sends what is due. While the bot or reminders are off they wait.
func (b *Bot) Remind(ctx context.Context, set settings.Settings) {
	if !set.Active || !set.Features.Reminders {
		return
	}
	b.unanswered(ctx)
	due, err := b.c.Store.ClaimDue(ctx, b.c.Now(), 20)
	if err != nil {
		b.c.Log.Warn("reminders", "err", err)
		return
	}
	for _, r := range due {
		b.remind(ctx, set, r)
	}
}
