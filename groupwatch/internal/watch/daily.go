package watch

import (
	"context"
	"time"

	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/groupwatch/internal/report"
	"github.com/mrjvadi/groupwatch/internal/store"
)

// ReportDaily publishes yesterday's report for every chat that has not had it.
// It is idempotent: the reports table remembers what went out, so running it
// hourly is how a missed night is repaired. A chat added today has no
// yesterday and is skipped.
func (w *Watcher) ReportDaily(ctx context.Context) {
	if err := w.Flush(ctx); err != nil {
		w.Log.Warn("flush before report failed", "err", err)
	}
	now := w.Now()
	yesterday := report.DayOf(now.AddDate(0, 0, -1))
	startOfToday := startOfDay(now)
	b := report.Builder{Store: w.Store, Bot: w.Bot}
	for _, c := range w.trackedChats() {
		if !c.AddedAt.Before(startOfToday) {
			continue
		}
		if err := w.reportOne(ctx, b, c, yesterday); err != nil {
			w.Log.Warn("daily report failed", "chat", c.ID, "err", err)
		}
	}
}

func (w *Watcher) reportOne(ctx context.Context, b report.Builder, c store.Chat, day string) error {
	done, err := w.Store.ReportDone(ctx, c.ID, day)
	if err != nil || done {
		return err
	}
	ev, err := b.Build(ctx, c, day)
	if err != nil {
		return err
	}
	if err := ev.Validate(); err != nil {
		return err
	}
	if err := w.Bus.Publish(ctx, publisherv1.SubjGroupActivity, ev); err != nil {
		return err
	}
	return w.Store.MarkReported(ctx, c.ID, day, ev.Score)
}

func startOfDay(t time.Time) time.Time {
	l := t.In(report.Tehran())
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, report.Tehran())
}

// Run drives the periodic work until ctx ends: flush every few minutes,
// sample members and publish due reports hourly, drop old hashes.
func (w *Watcher) Run(ctx context.Context, flushEvery, hourly time.Duration) {
	flush := time.NewTicker(flushEvery)
	defer flush.Stop()
	hour := time.NewTicker(hourly)
	defer hour.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			if err := w.Flush(final); err != nil {
				w.Log.Warn("final flush failed", "err", err)
			}
			cancel()
			return
		case <-flush.C:
			if err := w.Flush(ctx); err != nil {
				w.Log.Warn("flush failed", "err", err)
			}
		case <-hour.C:
			w.SampleMembers(ctx)
			w.ReportDaily(ctx)
			if err := w.Store.PruneHashes(ctx, w.Now()); err != nil {
				w.Log.Warn("prune failed", "err", err)
			}
		}
	}
}
