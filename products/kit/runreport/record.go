package runreport

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/pgstore"
)

// recording is the live run of subject that may be written to now: started,
// and not inside an outage.
const recording = `select id from report_runs r where subject = $1 and ended_at is null
	and (start_at is null or start_at <= $2)
	and not exists (select 1 from report_gaps g where g.run_id = r.id and g.closed_at is null and g.returned_at is null)`

func (s *Store) recordingRun(ctx context.Context, subject string, at time.Time) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, recording, subject, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, pgstore.Wrap("recording run", err)
}

// View records that user was shown the button. out says they were not a
// member at that moment; only such a person can later count as joined.
func (s *Store) View(ctx context.Context, subject string, user int64, out bool, at time.Time) error {
	id, err := s.recordingRun(ctx, subject, at)
	if err != nil || id == "" {
		return err
	}
	// One transaction: a retry after a failure must count the viewer once.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return pgstore.Wrap("view", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var first bool
	err = tx.QueryRow(ctx, `insert into report_viewers (run_id, user_id, first_at, last_at, was_out) values ($1,$2,$3,$3,$4)
		on conflict (instance_id, run_id, user_id) do update set shows = report_viewers.shows + 1, last_at = excluded.last_at,
		was_out = report_viewers.was_out or excluded.was_out returning shows = 1`, id, user, at, out).Scan(&first)
	if err != nil {
		return pgstore.Wrap("view", err)
	}
	if _, err := tx.Exec(ctx, "update report_runs set shows = shows + 1, viewers = viewers + $2 where id = $1", id, boolInt(first)); err != nil {
		return pgstore.Wrap("view", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return pgstore.Wrap("view", err)
	}
	return s.closeReached(ctx, id)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Join records that user, who saw the button while not a member, is inside
// now. Anyone else, and someone already recorded inside, changes nothing. A
// return after leaving is a new row and is not counted a second time.
func (s *Store) Join(ctx context.Context, subject string, user int64, source string, at time.Time) error {
	id, err := s.recordingRun(ctx, subject, at)
	if err != nil || id == "" {
		return err
	}
	return s.addMember(ctx, id, user, source, at)
}

// addMember is the one way a member is counted: the row lock of the run makes
// "was this person counted before" true for concurrent writers.
func (s *Store) addMember(ctx context.Context, run string, user int64, source string, at time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return pgstore.Wrap("join", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "select 1 from report_runs where id = $1 for update", run); err != nil {
		return pgstore.Wrap("join", err)
	}
	var before bool
	err = tx.QueryRow(ctx, "select exists(select 1 from report_members where run_id = $1 and user_id = $2)", run, user).Scan(&before)
	if err != nil {
		return pgstore.Wrap("join", err)
	}
	tag, err := tx.Exec(ctx, `insert into report_members (run_id, user_id, joined_at, source)
		select $1, $2, $3, $4 from report_viewers where run_id = $1 and user_id = $2 and was_out
		on conflict (instance_id, run_id, user_id) where left_at is null do nothing`, run, user, at, source)
	if err != nil {
		return pgstore.Wrap("join", err)
	}
	if tag.RowsAffected() == 1 && !before {
		if _, err := tx.Exec(ctx, "update report_runs set members = members + 1 where id = $1", run); err != nil {
			return pgstore.Wrap("join", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return pgstore.Wrap("join", err)
	}
	return s.closeReached(ctx, run)
}

// Leave closes the open stay of user in every run of subject, ended or not,
// except those in an outage. approx says the time is when it was noticed.
func (s *Store) Leave(ctx context.Context, subject string, user int64, approx bool, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update report_members m set left_at = $3, left_approx = $4
		from report_runs r where r.id = m.run_id and r.subject = $1 and m.user_id = $2 and m.left_at is null and m.joined_at <= $3
		and not exists (select 1 from report_gaps g where g.run_id = r.id and g.closed_at is null and g.returned_at is null)`,
		subject, user, at, approx)
	return pgstore.Wrap("leave", err)
}
