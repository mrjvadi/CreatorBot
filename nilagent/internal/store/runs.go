package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Outcomes of a run.
const (
	OK      = "ok"
	Failed  = "failed"
	Stopped = "stopped"
	Limited = "limited"
)

// Run is what happened to one message; it holds no text.
type Run struct {
	ID      int64
	User    int64
	Name    string
	Started time.Time
	Took    time.Duration
	Steps   int
	Tools   []string
	Tokens  int64
	Outcome string
	Error   string // a class, never a message
	// Chat is the group it was asked in, 0 in private; GroupTitle is read only.
	Chat       int64
	GroupTitle string
}

// AddRun records one.
func (s *Store) AddRun(ctx context.Context, r Run) error {
	if r.Tools == nil {
		r.Tools = []string{}
	}
	return s.exec(ctx, "run", `
		insert into runs (user_id, started_at, ms, steps, tools, tokens, outcome, error_class, chat_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		r.User, r.Started, r.Took.Milliseconds(), r.Steps, r.Tools, r.Tokens, r.Outcome, r.Error, r.Chat)
}

// Runs is a page of runs, the latest first, and how many match. outcome ""
// means any.
func (s *Store) Runs(ctx context.Context, outcome string, limit, offset int) ([]Run, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from runs where $1 = '' or outcome = $1`, outcome).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: runs: %w", err)
	}
	got, err := query(ctx, s, "runs", func(row pgx.CollectableRow) (Run, error) {
		var r Run
		var ms int64
		err := row.Scan(&r.ID, &r.User, &r.Name, &r.Started, &ms, &r.Steps, &r.Tools, &r.Tokens, &r.Outcome, &r.Error, &r.Chat, &r.GroupTitle)
		r.Took = time.Duration(ms) * time.Millisecond
		return r, err
	}, `select r.id, r.user_id, coalesce(p.name, ''), r.started_at, r.ms, r.steps, r.tools, r.tokens, r.outcome, r.error_class,
			r.chat_id, coalesce(g.title, '')
		from runs r left join people p on p.user_id = r.user_id left join groups g on g.id = r.chat_id
		where $1 = '' or r.outcome = $1 order by r.started_at desc, r.id desc limit $2 offset $3`, outcome, limit, offset)
	return got, total, err
}

// Day is the answers and failures of one calendar day.
type Day struct {
	Day     string
	Answers int
	Failed  int
}

// Today sums one day.
type Today struct {
	People, Answers, Failed int
	AvgMs                   int64
}

// Stats is today and the last seven days in the time zone zone; today is the
// last element of the week.
func (s *Store) Stats(ctx context.Context, now time.Time, zone string) (Today, []Day, error) {
	week, err := query(ctx, s, "week", pgx.RowToStructByPos[Day], `
		select to_char(d, 'YYYY-MM-DD'),
			(count(r.id) filter (where r.outcome = 'ok'))::int,
			(count(r.id) filter (where r.outcome = 'failed'))::int
		from generate_series(($1::timestamptz at time zone $2)::date - 6, ($1::timestamptz at time zone $2)::date, interval '1 day') d
		left join runs r on (r.started_at at time zone $2)::date = d::date
		group by d order by d`, now, zone)
	if err != nil {
		return Today{}, nil, err
	}
	var t Today
	err = s.pool.QueryRow(ctx, `
		select (count(distinct user_id))::int,
			(count(*) filter (where outcome = 'ok'))::int,
			(count(*) filter (where outcome = 'failed'))::int,
			coalesce(avg(ms) filter (where outcome = 'ok'), 0)::bigint
		from runs where (started_at at time zone $2)::date = ($1::timestamptz at time zone $2)::date`, now, zone).
		Scan(&t.People, &t.Answers, &t.Failed, &t.AvgMs)
	if err != nil {
		return Today{}, nil, fmt.Errorf("store: today: %w", err)
	}
	return t, week, nil
}
