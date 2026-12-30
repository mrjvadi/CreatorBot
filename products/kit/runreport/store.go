package runreport

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Store reads and writes the report tables of one tenant; the pool carries it.
type Store struct {
	pool *pgxpool.Pool
	now  func() time.Time
	// Ended is told, exactly once per run, that a limit closed it. Optional.
	Ended func(ctx context.Context, r Run)
	// Enforce reports whether limits are applied: caps, the time window and the
	// wait before a start. Nil: always.
	Enforce func(ctx context.Context) bool
	// Facts supplies the figures of a run whose numbers the product keeps
	// itself; nil result: the run is counted here. Optional.
	Facts func(ctx context.Context, r Run) (*Facts, error)
}

func (s *Store) enforcing(ctx context.Context) bool { return s.Enforce == nil || s.Enforce(ctx) }

// NewStore builds a Store; now may be nil.
func NewStore(pool *pgxpool.Pool, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{pool: pool, now: now}
}

const runCols = `id, subject, label, detail, started_at, counted_from, ended_at, end_reason,
	max_members, max_viewers, start_at, end_at, viewers, shows, members, shared, last_ok_at, lost, lost_at`

func scanRun(r pgx.Row) (Run, error) {
	var x Run
	err := r.Scan(&x.ID, &x.Subject, &x.Label, &x.Detail, &x.StartedAt, &x.CountedFrom, &x.EndedAt, &x.EndReason,
		&x.Limits.MaxMembers, &x.Limits.MaxViewers, &x.Limits.StartAt, &x.Limits.EndAt, &x.Viewers, &x.Shows, &x.Members, &x.Shared, &x.LastOKAt, &x.Lost, &x.LostAt)
	return x, err
}

func (s *Store) runs(ctx context.Context, where string, args ...any) ([]Run, error) {
	rows, err := s.pool.Query(ctx, "select "+runCols+" from report_runs "+where, args...)
	if err != nil {
		return nil, pgstore.Wrap("runs", err)
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, pgstore.Wrap("runs", err)
		}
		out = append(out, r)
	}
	return out, pgstore.Wrap("runs", rows.Err())
}

// Run reads one run by id.
func (s *Store) Run(ctx context.Context, id string) (Run, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, "select "+runCols+" from report_runs where id = $1", id))
	return r, pgstore.Wrap("run", err)
}

// Live is the run of subject that has not ended.
func (s *Store) Live(ctx context.Context, subject string) (Run, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, "select "+runCols+" from report_runs where subject = $1 and ended_at is null", subject))
	return r, pgstore.Wrap("live run", err)
}

// LiveRuns is every run that has not ended.
func (s *Store) LiveRuns(ctx context.Context) ([]Run, error) {
	return s.runs(ctx, "where ended_at is null")
}

// List is the newest runs first, of one subject or all ("").
func (s *Store) List(ctx context.Context, subject string, limit, offset int) ([]Run, int, error) {
	var total int
	err := s.pool.QueryRow(ctx, "select count(*) from report_runs where $1 = '' or subject = $1", subject).Scan(&total)
	if err != nil {
		return nil, 0, pgstore.Wrap("count runs", err)
	}
	out, err := s.runs(ctx, "where $1 = '' or subject = $1 order by started_at desc, id limit $2 offset $3", subject, limit, offset)
	return out, total, err
}

// Ensure returns the live run of subject, starting one when there is none.
// since is when the button began, for a row older than its report: nothing
// before now is counted, whatever since says.
func (s *Store) Ensure(ctx context.Context, subject, label, detail string, since time.Time) (Run, error) {
	now := s.now()
	if since.IsZero() || since.After(now) {
		since = now
	}
	for try := 0; try < 5; try++ {
		id, err := newCode()
		if err != nil {
			return Run{}, err
		}
		_, err = s.pool.Exec(ctx, `insert into report_runs (id, subject, label, detail, started_at, counted_from, last_ok_at)
			values ($1,$2,$3,$4,$5,$6,$6) on conflict do nothing`, id, subject, label, detail, since, now)
		if err != nil {
			return Run{}, pgstore.Wrap("start run", err)
		}
		r, err := s.Live(ctx, subject)
		if !errors.Is(err, pgstore.ErrNotFound) {
			return r, err
		}
	}
	return Run{}, errors.New("runreport: could not make a free id")
}

// End closes the live run of subject; no live run is not an error.
func (s *Store) End(ctx context.Context, subject, reason string) error {
	_, err := s.pool.Exec(ctx, "update report_runs set ended_at = $3, end_reason = $2 where subject = $1 and ended_at is null",
		subject, reason, s.now())
	return pgstore.Wrap("end run", err)
}

// Restart ends the live run and starts a new one with the same limits except a
// time window that is already over.
func (s *Store) Restart(ctx context.Context, subject string) (Run, error) {
	old, err := s.Live(ctx, subject)
	if errors.Is(err, pgstore.ErrNotFound) {
		list, _, lerr := s.List(ctx, subject, 1, 0)
		if lerr != nil || len(list) == 0 {
			return Run{}, err
		}
		old = list[0]
	} else if err != nil {
		return Run{}, err
	}
	if err := s.End(ctx, subject, EndRestarted); err != nil {
		return Run{}, err
	}
	if _, err := s.Ensure(ctx, subject, old.Label, old.Detail, time.Time{}); err != nil {
		return Run{}, err
	}
	limits := old.Limits
	if limits.EndAt != nil && !limits.EndAt.After(s.now()) {
		limits.StartAt, limits.EndAt = nil, nil
	}
	return s.SetLimits(ctx, subject, limits)
}

// SetLimits changes the live run's limits; the run stays the same. A limit
// already passed closes it at once.
func (s *Store) SetLimits(ctx context.Context, subject string, l Limits) (Run, error) {
	if err := l.Validate(); err != nil {
		return Run{}, err
	}
	r, err := scanRun(s.pool.QueryRow(ctx, `update report_runs set max_members = $2, max_viewers = $3, start_at = $4, end_at = $5
		where subject = $1 and ended_at is null returning `+runCols, subject, l.MaxMembers, l.MaxViewers, l.StartAt, l.EndAt))
	if err != nil {
		return Run{}, pgstore.Wrap("set limits", err)
	}
	if err := s.closeReached(ctx, r.ID); err != nil {
		return Run{}, err
	}
	return s.Run(ctx, r.ID)
}

// Describe keeps the label and detail of the live run current.
func (s *Store) Describe(ctx context.Context, subject, label, detail string) error {
	_, err := s.pool.Exec(ctx, "update report_runs set label = $2, detail = $3 where subject = $1 and ended_at is null", subject, label, detail)
	return pgstore.Wrap("describe run", err)
}

// Share turns the read-only link of one run on or off.
func (s *Store) Share(ctx context.Context, id string, on bool) error {
	tag, err := s.pool.Exec(ctx, "update report_runs set shared = $2 where id = $1", id, on)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	return pgstore.Wrap("share run", err)
}

// closeReached ends run id if a limit is reached. The update matches only a
// live run, so of any number of concurrent writers exactly one ends it and
// tells Ended.
func (s *Store) closeReached(ctx context.Context, id string) error {
	if !s.enforcing(ctx) {
		return nil
	}
	r, err := scanRun(s.pool.QueryRow(ctx, `update report_runs set ended_at = $2, end_reason = case
			when max_members > 0 and members >= max_members then '`+EndMembers+`'
			when max_viewers > 0 and viewers >= max_viewers then '`+EndViewers+`'
			else '`+EndTime+`' end
		where id = $1 and ended_at is null and (max_members > 0 and members >= max_members
			or max_viewers > 0 and viewers >= max_viewers or end_at <= $2)
		returning `+runCols, id, s.now()))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return pgstore.Wrap("close run", err)
	}
	if s.Ended != nil {
		s.Ended(ctx, r)
	}
	return nil
}

// Expire ends the runs whose end time has come; call it every minute or so.
func (s *Store) Expire(ctx context.Context) error {
	due, err := s.runs(ctx, "where ended_at is null and end_at <= $1", s.now())
	if err != nil {
		return err
	}
	for _, r := range due {
		if err := s.closeReached(ctx, r.ID); err != nil {
			return err
		}
	}
	return nil
}

// Waiting is the subjects whose live run has not started yet.
func (s *Store) Waiting(ctx context.Context) (map[string]bool, error) {
	if !s.enforcing(ctx) {
		return nil, nil
	}
	due, err := s.runs(ctx, "where ended_at is null and start_at > $1", s.now())
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(due))
	for _, r := range due {
		out[r.Subject] = true
	}
	return out, nil
}
