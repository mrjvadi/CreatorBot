package broadcast

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The engine's view of a Feed.

var _ Queue = feedQueue{}

type feedQueue struct{ f *Feed }

// Queue is the Feed as the Runner reads it.
func (f *Feed) Queue() Queue { return feedQueue{f} }

// next picks what to send now: the one already running, else the oldest
// queued one, which starts here and has its total fixed.
func (q feedQueue) Running(ctx context.Context) (Broadcast, bool, error) {
	var id int64
	var status string
	var wait *time.Time
	err := q.f.c.DB.QueryRow(ctx, `select id, status, limited_until from `+q.f.t+`
		where status in ('queued', 'running') order by status = 'running' desc, id limit 1`).Scan(&id, &status, &wait)
	if errors.Is(err, pgx.ErrNoRows) {
		return Broadcast{}, false, nil
	}
	if err != nil {
		return Broadcast{}, false, q.f.fail("next broadcast", err)
	}
	if status == PostQueued {
		if _, err := q.f.c.DB.Exec(ctx, `update `+q.f.t+` set status = 'running', started_at = coalesce(started_at, now()),
			total = case when started_at is null then (select count(*) from (select broadcasts.*) post, lateral (`+q.f.c.Recipients+`) r) else total end
			where id = $1 and status = 'queued'`, id); err != nil {
			return Broadcast{}, false, q.f.fail("start broadcast", err)
		}
	}
	return Broadcast{ID: id, Status: Running, WaitUntil: wait}, true, nil
}

// Recover counts a person taken and never settled as failed (or unknown, where
// the product keeps that apart): the message may have arrived, so it is not
// sent again.
func (q feedQueue) Recover(ctx context.Context, id int64) (int, error) {
	column := "failed"
	if q.f.c.Segmented {
		column = "unknown"
	}
	tag, err := q.f.c.DB.Exec(ctx, `update `+q.f.t+` set `+column+` = `+column+` + 1, in_flight = null
		where id = $1 and in_flight is not null`, id)
	return int(tag.RowsAffected()), q.f.c.Wrap("recover", err)
}

// Claim moves the cursor past the next recipient before they are sent to. The
// row lock makes a second process take someone else.
func (q feedQueue) Claim(ctx context.Context, id int64) (int64, bool, error) {
	tx, err := q.f.c.DB.Begin(ctx)
	if err != nil {
		return 0, false, q.f.fail("claim", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var cursor, user int64
	err = tx.QueryRow(ctx, `select cursor from `+q.f.t+` where id = $1 and status = 'running' for update`, id).Scan(&cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, q.f.fail("claim", err)
	}
	err = tx.QueryRow(ctx, `select a.id from (select * from `+q.f.t+` where id = $2) post,
		lateral (`+q.f.c.Recipients+`) a(id) where a.id > $1 order by a.id limit 1`, cursor, id).Scan(&user)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, q.f.fail("claim", err)
	}
	if _, err := tx.Exec(ctx, `update `+q.f.t+` set cursor = $2, in_flight = $2 where id = $1`, id, user); err != nil {
		return 0, false, q.f.fail("claim", err)
	}
	return user, true, q.f.c.Wrap("claim", tx.Commit(ctx))
}

// Settle counts what became of a claimed person. An unclear answer counts as
// failed, or as unknown where the product keeps that apart.
func (q feedQueue) Settle(ctx context.Context, id, user int64, to State) error {
	column := "failed"
	switch {
	case to == Sent:
		column = "sent"
	case to == Blocked:
		column = "blocked"
	case to == Unknown && q.f.c.Segmented:
		column = "unknown"
	}
	_, err := q.f.c.DB.Exec(ctx, `update `+q.f.t+` set `+column+` = `+column+` + 1,
		in_flight = null, limited_until = null where id = $1 and in_flight = $2`, id, user)
	return q.f.c.Wrap("settle", err)
}

// Release moves the cursor back before a person nothing was delivered to; the
// wait survives a restart.
func (q feedQueue) Release(ctx context.Context, id, user int64, until time.Time) error {
	_, err := q.f.c.DB.Exec(ctx, `update `+q.f.t+` set cursor = $2::bigint - 1, in_flight = null, limited_until = $3
		where id = $1 and in_flight = $2`, id, user, until)
	return q.f.c.Wrap("release", err)
}

// Finish marks a running broadcast with nobody left as done.
func (q feedQueue) Finish(ctx context.Context, id int64) error {
	_, err := q.f.c.DB.Exec(ctx, `update `+q.f.t+` set status = 'done', finished_at = now()
		where id = $1 and status = 'running' and not exists (
			select 1 from (select broadcasts.*) post, lateral (`+q.f.c.Recipients+`) a(id) where a.id > broadcasts.cursor)`, id)
	return q.f.c.Wrap("finish", err)
}

// Halt pauses a running broadcast and says why.
func (q feedQueue) Halt(ctx context.Context, id int64, reason string) error {
	_, err := q.f.c.DB.Exec(ctx, `update `+q.f.t+` set status = 'ready', paused_at = now(), last_error = $2, limited_until = null
		where id = $1 and status = 'running'`, id, reason)
	return q.f.c.Wrap("halt", err)
}

// Fail ends a broadcast that cannot go on (the source message is gone), so it
// does not fail once per person.
func (q feedQueue) Fail(ctx context.Context, id int64, reason string) error {
	return q.f.FailBroadcast(ctx, id, reason)
}

// FailBroadcast ends a queued or running broadcast with a reason.
func (f *Feed) FailBroadcast(ctx context.Context, id int64, reason string) error {
	if len(reason) > 300 {
		reason = strings.ToValidUTF8(reason[:300], "") // never half a character
	}
	_, err := f.c.DB.Exec(ctx, `update `+f.t+` set status = 'failed', finished_at = now(), last_error = $2,
		limited_until = null, in_flight = null where id = $1 and status in ('queued', 'running')`, id, reason)
	return f.c.Wrap("fail broadcast", err)
}

// LimitBroadcast records that the run waits out a 429 until the given time, so
// screens can say so.
func (f *Feed) LimitBroadcast(ctx context.Context, id int64, until time.Time) error {
	_, err := f.c.DB.Exec(ctx, `update `+f.t+` set limited_until = $2 where id = $1`, id, until)
	return f.c.Wrap("limit broadcast", err)
}
