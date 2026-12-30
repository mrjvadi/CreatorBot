package forcejoin

import (
	"context"
	"html"
	"time"

	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/runreport"
)

// recheckBatch is how many people one Tick asks about, under Telegram's limits.
const recheckBatch = 20

// updatesKept is how long Telegram holds updates for a bot that is not reading.
const updatesKept = 24 * time.Hour

// Cover records that the locked chat can (ok) or cannot be checked now, as the
// bot learns it: from my_chat_member (at and by set) or from the sweep (at
// zero). A chat the paired member bot still covers is not an outage.
//
// handled is true when the admins need no other warning about chat: it can
// still be checked, or the outage of every active lock on it is on its report
// (written about now, or already open). It is false when there is no such lock,
// when a lock has no live report and when the outage could not be written.
func (x *Reports) Cover(ctx context.Context, chat int64, ok bool, at time.Time, by int64) (handled bool) {
	locks, err := x.Repo.Locks(ctx)
	if err != nil {
		x.warn("read locks", err)
		return false
	}
	found, unrecorded := false, false
	for _, l := range locks {
		if l.ChatID != chat || chat == 0 || !l.Active {
			continue
		}
		found = true
		if ok || x.Verifier.covered(ctx, chat) {
			x.warn("back in a chat", x.Runs.Return(ctx, Subject(l.ID)))
			x.warn("note a good check", x.Runs.Alive(ctx, Subject(l.ID)))
			continue
		}
		o, opened, err := x.Runs.Lose(ctx, Subject(l.ID), at, by)
		x.warn("record an outage", err)
		if opened {
			x.notify(ctx, outageText("forcejoin.lost_chat", o))
			continue
		}
		// Nothing was opened: an outage already open, unless there is no
		// live report to put one on.
		if err == nil {
			_, err = x.Runs.Live(ctx, Subject(l.ID))
		}
		unrecorded = unrecorded || err != nil
	}
	return found && !unrecorded
}

// Missed applies the outage rule to our own downtime: what happened in a chat
// longer ago than Telegram keeps updates is lost, so the numbers are good up to
// the last good check and everyone is checked again.
func (x *Reports) Missed(ctx context.Context) {
	runs, err := x.Runs.LiveRuns(ctx)
	if err != nil {
		x.warn("read runs", err)
		return
	}
	late := false
	for _, r := range runs {
		if time.Since(r.LastOKAt) <= updatesKept || x.justFound(ctx, r.ID) {
			continue
		}
		o, opened, err := x.Runs.Lose(ctx, r.Subject, time.Time{}, 0)
		x.warn("record an outage", err)
		if opened {
			late = true
			x.notify(ctx, outageText("forcejoin.missed", o))
		}
	}
	if late {
		x.Sweep(ctx) // back at once where the bot is still an admin
	}
}

// justFound is true when an outage of the run is open and was found too lately
// to have lost anything since; its re-check is still to finish.
func (x *Reports) justFound(ctx context.Context, run string) bool {
	gaps, err := x.Runs.Gaps(ctx, run)
	x.warn("read outages", err)
	for _, g := range gaps {
		if g.ClosedAt == nil && time.Since(g.FoundAt) <= updatesKept {
			return true
		}
	}
	return false
}

// Sweep checks every locked chat, for the updates that never came. Telegram
// not answering changes nothing.
func (x *Reports) Sweep(ctx context.Context) {
	locks, err := x.Repo.Locks(ctx)
	if err != nil {
		x.warn("read locks", err)
		return
	}
	for _, l := range locks {
		if !l.Active || l.ChatID == 0 {
			continue
		}
		switch x.Verifier.Check(ctx, l.ChatID) {
		case CheckOK:
			x.Cover(ctx, l.ChatID, true, time.Time{}, 0)
		case CheckNotAdmin, CheckNoChat:
			x.Cover(ctx, l.ChatID, false, time.Time{}, 0)
		}
	}
}

// Tick ends the runs whose time is over and goes on with any re-check.
func (x *Reports) Tick(ctx context.Context) {
	x.warn("end timed runs", x.Runs.Expire(ctx))
	x.warn("re-check after an outage", x.Runs.Recheck(ctx, x.check, recheckBatch))
}

// Run records, ticks every few seconds and sweeps every few minutes, until ctx
// ends.
func (x *Reports) Run(ctx context.Context) {
	x.warn("match the runs to the locks", x.Sync(ctx))
	x.Missed(ctx)
	done := make(chan struct{})
	go func() { x.Recorder.Run(ctx); close(done) }()
	tick, sweep := time.NewTicker(5*time.Second), time.NewTicker(10*time.Minute)
	defer tick.Stop()
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			<-done
			return
		case <-tick.C:
			x.Tick(ctx)
		case <-sweep.C:
			x.Sweep(ctx)
		}
	}
}

// Notice writes one message to the admins in the language it is given.
type Notice func(lang.Printer) string

func outageText(key string, o runreport.Outage) Notice {
	return func(p lang.Printer) string {
		return p.T(key, lang.V{"name": html.EscapeString(o.Run.Label), "time": p.DateTime(o.ValidUntil),
			"count": o.Run.Members, "id": o.Run.ID})
	}
}

func endedText(r runreport.Run) Notice {
	return func(p lang.Printer) string {
		return p.T("forcejoin.full", lang.V{"name": html.EscapeString(r.Label),
			"members": r.Members, "viewers": r.Viewers, "id": r.ID})
	}
}
