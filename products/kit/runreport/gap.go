package runreport

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Outage is what Lose found, for the notice.
type Outage struct {
	Run        Run
	ValidUntil time.Time
}

// Alive notes that the chat of subject was checked successfully now. It is
// the valid_until of an outage found later.
func (s *Store) Alive(ctx context.Context, subject string) error {
	_, err := s.pool.Exec(ctx, `update report_runs r set last_ok_at = $2 where subject = $1 and ended_at is null
		and not exists (select 1 from report_gaps g where g.run_id = r.id and g.closed_at is null)`, subject, s.now())
	return pgstore.Wrap("alive", err)
}

// Lose records that the bot can no longer see the chat of subject. at is the
// moment Telegram reported it; zero means it was found by checking, and the
// numbers are good only up to the last successful check. opened is true for
// the one call that must send the notice.
func (s *Store) Lose(ctx context.Context, subject string, at time.Time, by int64) (o Outage, opened bool, err error) {
	r, err := s.Live(ctx, subject)
	if errors.Is(err, pgstore.ErrNotFound) {
		return Outage{}, false, nil
	}
	if err != nil {
		return Outage{}, false, err
	}
	found := s.now()
	if at.IsZero() {
		at = r.LastOKAt
	}
	// A second loss during the re-check keeps the first valid_until: nothing
	// after it has been confirmed yet.
	err = s.pool.QueryRow(ctx, `insert into report_gaps (run_id, valid_until, found_at, by_user) values ($1,$2,$3,$4)
		on conflict (instance_id, run_id) where closed_at is null do update
		set returned_at = null, phase = 1, cursor_id = 0, total = 0, done = 0, found_at = excluded.found_at, by_user = excluded.by_user,
		by_loss = false, valid_until = case when report_gaps.by_loss then excluded.valid_until else report_gaps.valid_until end
		where report_gaps.returned_at is not null returning valid_until`, r.ID, at, found, by).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return Outage{}, false, nil
	}
	if err != nil {
		return Outage{}, false, pgstore.Wrap("lose", err)
	}
	return Outage{Run: r, ValidUntil: at}, true, nil
}

// Return records that the bot is back; the re-check then runs (Recheck).
func (s *Store) Return(ctx context.Context, subject string) error {
	now := s.now()
	_, err := s.pool.Exec(ctx, `update report_gaps g set returned_at = $2, total =
			(select count(*) from report_members m where m.run_id = g.run_id and m.left_at is null) +
			(select count(*) from report_viewers v where v.run_id = g.run_id and v.was_out
				and not exists (select 1 from report_members m where m.run_id = v.run_id and m.user_id = v.user_id))
		from report_runs r where r.id = g.run_id and r.subject = $1 and g.closed_at is null and g.returned_at is null`, subject, now)
	return pgstore.Wrap("return", err)
}

// people counts who a re-check of run g.run_id has to ask about.
const people = `(select count(*) from report_members m where m.run_id = g.run_id and m.left_at is null) +
	(select count(*) from report_viewers v where v.run_id = g.run_id and v.was_out
		and not exists (select 1 from report_members m where m.run_id = v.run_id and m.user_id = v.user_id))`

// Lost records that n events of subject could not be written, which the report
// says for good, and starts a re-check: it repairs what Telegram can still
// answer (who of the recorded members is gone, who of those who saw the button
// is inside). An event of someone never recorded as seeing it stays lost.
func (s *Store) Lost(ctx context.Context, subject string, n int) error {
	now := s.now()
	var run string
	err := s.pool.QueryRow(ctx, `update report_runs set lost = lost + $2, lost_at = $3 where id =
		(select id from report_runs where subject = $1 order by (ended_at is null) desc, started_at desc limit 1)
		returning id`, subject, n, now).Scan(&run)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return pgstore.Wrap("lost", err)
	}
	var gap int64
	err = s.pool.QueryRow(ctx, `insert into report_gaps (run_id, valid_until, found_at, returned_at, by_loss) values ($1,$2,$2,$2,true)
		on conflict (instance_id, run_id) where closed_at is null do update set phase = 1, cursor_id = 0, done = 0
		where report_gaps.by_loss returning id`, run, now).Scan(&gap)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // an outage is open: its re-check covers this
	}
	if err != nil {
		return pgstore.Wrap("lost", err)
	}
	_, err = s.pool.Exec(ctx, "update report_gaps g set total = "+people+" where g.id = $1", gap)
	return pgstore.Wrap("lost", err)
}

// Gaps is every outage of a run, oldest first.
func (s *Store) Gaps(ctx context.Context, run string) ([]Gap, error) {
	rows, err := s.pool.Query(ctx, `select id, valid_until, found_at, by_user, returned_at, closed_at, total, done
		from report_gaps where run_id = $1 and not by_loss order by id`, run)
	if err != nil {
		return nil, pgstore.Wrap("gaps", err)
	}
	defer rows.Close()
	var out []Gap
	for rows.Next() {
		var g Gap
		if err := rows.Scan(&g.ID, &g.ValidUntil, &g.FoundAt, &g.ByUser, &g.ReturnedAt, &g.ClosedAt, &g.Total, &g.Done); err != nil {
			return nil, pgstore.Wrap("gaps", err)
		}
		out = append(out, g)
	}
	return out, pgstore.Wrap("gaps", rows.Err())
}
