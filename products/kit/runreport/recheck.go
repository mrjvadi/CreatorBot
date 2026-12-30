package runreport

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Checker says whether user is inside the chat of subject. known is false when
// nobody can say now (an error, Telegram asking to slow down): the re-check
// waits and asks again.
type Checker func(ctx context.Context, subject string, user int64) (in, known bool)

// The phases of a re-check.
const (
	phaseMembers = 1 // those recorded inside: still there?
	phaseViewers = 2 // those who saw the button and were not: inside now?
)

type pending struct {
	gap, cursor int64
	phase       int
	run         string
	subject     string
}

// Recheck asks about at most limit people across the returned outages, keeping
// its place in the database, and closes an outage when everyone was asked. The
// caller sets the pace by how often it calls.
func (s *Store) Recheck(ctx context.Context, check Checker, limit int) error {
	for limit > 0 {
		var p pending
		err := s.pool.QueryRow(ctx, `select g.id, g.cursor_id, g.phase, r.id, r.subject from report_gaps g join report_runs r on r.id = g.run_id
			where g.closed_at is null and g.returned_at is not null order by g.id limit 1`).Scan(&p.gap, &p.cursor, &p.phase, &p.run, &p.subject)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return pgstore.Wrap("recheck", err)
		}
		n, stop, err := s.step(ctx, p, check, limit)
		if err != nil || stop {
			return err
		}
		limit -= n
	}
	return nil
}

// step asks about the next people of one phase.
func (s *Store) step(ctx context.Context, p pending, check Checker, limit int) (n int, stop bool, err error) {
	users, err := s.toAsk(ctx, p, limit)
	if err != nil {
		return 0, false, err
	}
	if len(users) == 0 {
		return 0, false, s.advance(ctx, p)
	}
	for _, u := range users {
		in, known := check(ctx, p.subject, u)
		if !known {
			return n, true, nil
		}
		if err := s.apply(ctx, p, u, in); err != nil {
			return n, false, err
		}
		if _, err := s.pool.Exec(ctx, "update report_gaps set cursor_id = $2, done = done + 1 where id = $1", p.gap, u); err != nil {
			return n, false, pgstore.Wrap("recheck", err)
		}
		n++
	}
	return n, false, nil
}

func (s *Store) toAsk(ctx context.Context, p pending, limit int) ([]int64, error) {
	q := `select user_id from report_members where run_id = $1 and left_at is null and user_id > $2 order by user_id limit $3`
	if p.phase == phaseViewers {
		q = `select user_id from report_viewers v where run_id = $1 and was_out and user_id > $2
			and not exists (select 1 from report_members m where m.run_id = v.run_id and m.user_id = v.user_id) order by user_id limit $3`
	}
	rows, err := s.pool.Query(ctx, q, p.run, p.cursor, limit)
	if err != nil {
		return nil, pgstore.Wrap("recheck", err)
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	return users, pgstore.Wrap("recheck", err)
}

// apply records one answer. When either happened is unknown: a leave is marked
// as inside the outage, a join starts now.
func (s *Store) apply(ctx context.Context, p pending, user int64, in bool) error {
	switch {
	case p.phase == phaseMembers && !in:
		_, err := s.pool.Exec(ctx, `update report_members set left_at = $3, left_approx = true, left_in_gap = true
			where run_id = $1 and user_id = $2 and left_at is null`, p.run, user, s.now())
		return pgstore.Wrap("recheck", err)
	case p.phase == phaseViewers && in:
		var live bool
		if err := s.pool.QueryRow(ctx, "select ended_at is null from report_runs where id = $1", p.run).Scan(&live); err != nil {
			return pgstore.Wrap("recheck", err)
		}
		if live {
			return s.addMember(ctx, p.run, user, SourceRecheck, s.now())
		}
	}
	return nil
}

// advance moves to the next phase, or closes the outage.
func (s *Store) advance(ctx context.Context, p pending) error {
	q := "update report_gaps set phase = 2, cursor_id = 0 where id = $1 and returned_at is not null"
	args := []any{p.gap}
	if p.phase == phaseViewers {
		q = "update report_gaps set closed_at = $2 where id = $1 and returned_at is not null"
		args = append(args, s.now())
		if _, err := s.pool.Exec(ctx, "update report_runs set last_ok_at = $2 where id = $1", p.run, s.now()); err != nil {
			return pgstore.Wrap("recheck", err)
		}
	}
	_, err := s.pool.Exec(ctx, q, args...)
	return pgstore.Wrap("recheck", err)
}
