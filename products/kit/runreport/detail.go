package runreport

// Events that reach a report from another bot, later and possibly more than
// once: a sighting reported by the bot that showed a button, a stay kept by the
// ممبر that made the invite link. Each is written so that writing it again
// changes nothing.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Seen records that user was shown the button of subject's newest run while it
// ran. Unlike View it counts people only, never showings, so a repeated report
// changes nothing. An outage does not stop it: another bot saw this, not the
// one that lost the chat.
func (s *Store) Seen(ctx context.Context, subject string, user int64, at time.Time) error {
	var id string
	err := s.pool.QueryRow(ctx, `select id from report_runs where subject = $1 and (start_at is null or start_at <= $2)
		and (ended_at is null or ended_at >= $2) order by (ended_at is null) desc, started_at desc limit 1`, subject, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return pgstore.Wrap("seen", err)
	}
	_, err = s.pool.Exec(ctx, `with seen as (insert into report_viewers (run_id, user_id, first_at, last_at) values ($1,$2,$3,$3)
			on conflict (instance_id, run_id, user_id) do nothing returning 1)
		update report_runs set viewers = viewers + 1 where id = $1 and exists (select 1 from seen)`, id, user, at)
	if err != nil {
		return pgstore.Wrap("seen", err)
	}
	return s.closeReached(ctx, id)
}

// Arrive records that user came in through subject's own link, whether or not
// anyone reported showing it to them. Someone already inside changes nothing.
func (s *Store) Arrive(ctx context.Context, subject string, user int64, source string, at time.Time) error {
	id, err := s.recordingRun(ctx, subject, at)
	if err != nil || id == "" {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return pgstore.Wrap("arrive", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The run's row lock makes "counted before" true for concurrent writers.
	if _, err := tx.Exec(ctx, "select 1 from report_runs where id = $1 for update", id); err != nil {
		return pgstore.Wrap("arrive", err)
	}
	var before bool
	err = tx.QueryRow(ctx, "select exists(select 1 from report_members where run_id = $1 and user_id = $2)", id, user).Scan(&before)
	if err != nil {
		return pgstore.Wrap("arrive", err)
	}
	tag, err := tx.Exec(ctx, `insert into report_members (run_id, user_id, joined_at, source) values ($1,$2,$3,$4)
		on conflict (instance_id, run_id, user_id) where left_at is null do nothing`, id, user, at, source)
	if err != nil {
		return pgstore.Wrap("arrive", err)
	}
	if tag.RowsAffected() == 1 && !before {
		if _, err := tx.Exec(ctx, "update report_runs set members = members + 1 where id = $1", id); err != nil {
			return pgstore.Wrap("arrive", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return pgstore.Wrap("arrive", err)
	}
	return s.closeReached(ctx, id)
}

// LeaveAll is Leave for every subject that starts with prefix: a person who
// leaves a chat carries no link name.
func (s *Store) LeaveAll(ctx context.Context, prefix string, user int64, approx bool, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update report_members m set left_at = $3, left_approx = $4
		from report_runs r where r.id = m.run_id and starts_with(r.subject, $1) and m.user_id = $2 and m.left_at is null and m.joined_at <= $3
		and not exists (select 1 from report_gaps g where g.run_id = r.id and g.closed_at is null and g.returned_at is null)`,
		prefix, user, at, approx)
	return pgstore.Wrap("leave", err)
}

// StayRecord is one stay as the bot that saw it keeps it.
type StayRecord struct {
	User              int64
	Joined            time.Time
	Left              *time.Time
	LeftApprox, InGap bool
	Source            string
}

// PutStay copies a stay kept elsewhere onto the newest run of subject, adding
// it or bringing its leave up to date. The run's member count is not touched:
// its owner sets it (Tally). A stay that began after the run ended, or a
// subject without a run, is left out.
func (s *Store) PutStay(ctx context.Context, subject string, x StayRecord) error {
	r, err := s.Latest(ctx, subject)
	if errors.Is(err, pgstore.ErrNotFound) {
		return nil
	}
	if err != nil || r.EndedAt != nil && x.Joined.After(*r.EndedAt) {
		return err
	}
	var id int64
	err = s.pool.QueryRow(ctx, "select id from report_members where run_id = $1 and user_id = $2 and joined_at = $3",
		r.ID, x.User, x.Joined).Scan(&id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, err = s.pool.Exec(ctx, `insert into report_members (run_id, user_id, joined_at, left_at, left_approx, left_in_gap, source)
			values ($1,$2,$3,$4,$5,$6,$7) on conflict do nothing`, r.ID, x.User, x.Joined, x.Left, x.LeftApprox, x.InGap, x.Source)
	case err == nil && x.Left != nil:
		_, err = s.pool.Exec(ctx, "update report_members set left_at = $2, left_approx = $3, left_in_gap = $4 where id = $1",
			id, x.Left, x.LeftApprox, x.InGap)
	}
	return pgstore.Wrap("put stay", err)
}
