package runreport

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Facts are the figures of a run whose numbers the product keeps itself, so
// nothing is counted a second time: daily counts from the source of record,
// the posts of a banner and the runs that are parts of this one.
type Facts struct {
	Chart []Day
	Posts []Post
	Sends int // every send, when Posts holds only the newest
	Parts []Part
}

// Why a post is where it is.
const (
	PostLive     = "live"
	PostFinished = "finished"
	PostManual   = "manual"
	PostNotSent  = "not_sent"
	PostBotLeft  = "bot_left"
)

// Post is one send of a banner into a channel. A nil field is not known or
// hidden; it is never filled with a guess.
type Post struct {
	Banner      string     `json:"banner"`
	Chat        string     `json:"chat"`
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
	SentAt      *time.Time `json:"sent_at,omitempty"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	// Deleted says the bot took the messages down at EndedAt; false: they were
	// left in the channel.
	Deleted bool `json:"deleted,omitempty"`
	// Seconds is how long it was on the channel, counted only while the bot
	// could see it; Approx says it may be longer.
	Seconds *int64 `json:"seconds,omitempty"`
	Approx  bool   `json:"approx,omitempty"`
	// Remaining is how long it still stays, in seconds, when it is live.
	Remaining *int64 `json:"remaining,omitempty"`
	Messages  int    `json:"messages"`
	Link      string `json:"link,omitempty"`
	Status    string `json:"status"`
	// Text is what was sent, kept as it was then; "" when it was not stored.
	Text string `json:"text,omitempty"`
}

// Part is a sub-report.
type Part struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Joined *int   `json:"joined,omitempty"`
}

// hidePost leaves out what the owner hides.
func hidePost(p Post, v Visible) Post {
	if !v.Has(ShowTimes) {
		p.ScheduledAt, p.SentAt, p.EndedAt, p.Seconds, p.Remaining = nil, nil, nil, nil, nil
	}
	return p
}

// addFacts puts the product's own figures on a report, hidden parts left out.
func (s *Store) addFacts(ctx context.Context, out *Report, r Run, v Visible, m Metrics) error {
	if s.Facts == nil {
		return nil
	}
	f, err := s.Facts(ctx, r)
	if err != nil || f == nil {
		return err
	}
	out.External = true
	if out.Times != nil {
		out.Times.CountedFrom = out.Times.StartedAt
	}
	if v.Has(ShowChart) {
		out.Chart = withJoins(out.Chart, f.Chart, v.Has(ShowMembers) && !m.NoMembers)
	}
	for _, p := range f.Posts {
		out.Posts = append(out.Posts, hidePost(p, v))
	}
	out.Sends = f.Sends
	for _, p := range f.Parts {
		if !v.Has(ShowMembers) {
			p.Joined = nil
		}
		out.Parts = append(out.Parts, p)
	}
	return nil
}

// withJoins lays the product's daily joins over the run's own days: for a day
// both know, the product's join count is the one of record.
func withJoins(days, facts []Day, shown bool) []Day {
	at := make(map[string]int, len(days))
	for i, d := range days {
		at[d.Day] = i
	}
	for _, d := range facts {
		if !shown {
			d.Joined = 0
		}
		if i, ok := at[d.Day]; ok {
			days[i].Joined = d.Joined
			continue
		}
		days = append(days, d)
	}
	slices.SortStableFunc(days, func(a, b Day) int { return strings.Compare(a.Day, b.Day) })
	return days
}

// Tally sets the member count of the newest run of subject to the total its
// source of record says, and applies the limits.
func (s *Store) Tally(ctx context.Context, subject string, members int) error {
	var id string
	err := s.pool.QueryRow(ctx, `update report_runs set members = $2 where id =
		(select id from report_runs where subject = $1 order by (ended_at is null) desc, started_at desc limit 1)
		and members <> $2 returning id`, subject, members).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return pgstore.Wrap("tally", err)
	}
	return s.closeReached(ctx, id)
}

// AliveAt is Alive for a check made at a known earlier moment.
func (s *Store) AliveAt(ctx context.Context, subject string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update report_runs r set last_ok_at = greatest(last_ok_at, $2) where subject = $1 and ended_at is null
		and not exists (select 1 from report_gaps g where g.run_id = r.id and g.closed_at is null)`, subject, at)
	return pgstore.Wrap("alive", err)
}

// Latest is the newest run of subject, ended or not.
func (s *Store) Latest(ctx context.Context, subject string) (Run, error) {
	runs, err := s.runs(ctx, "where subject = $1 order by (ended_at is null) desc, started_at desc limit 1", subject)
	if err == nil && len(runs) == 0 {
		err = pgstore.ErrNotFound
	}
	if err != nil {
		return Run{}, err
	}
	return runs[0], nil
}
