package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/nilagent/internal/profile"
)

// faded is the weight of a fact now: topics halve every thirty days unused.
const faded = `case when kind in ('tech', 'news_topic', 'interest')
	then weight * power(0.5, greatest(extract(epoch from ($2::timestamptz - last_seen)), 0) / 2592000) else weight end`

// Learn keeps one fact from the person's own words. A kind of which there is
// one is replaced, a topic named again grows, and only the strongest
// profile.MaxFacts stay.
func (s *Store) Learn(ctx context.Context, user int64, f profile.Fact, now time.Time) error {
	key := profile.Key(f.Value)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1::bigint)`, user); err != nil {
			return err
		}
		if profile.Single(f.Kind) {
			if _, err := tx.Exec(ctx, `delete from profile_facts where user_id = $1 and kind = $2 and value_key <> $3`, user, f.Kind, key); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			insert into profile_facts (user_id, kind, value, value_key, first_seen, last_seen) values ($1, $3, $4, $5, $2, $2)
			on conflict (user_id, kind, value_key) do update set value = excluded.value,
				weight = (`+`case when profile_facts.kind in ('tech', 'news_topic', 'interest')
					then profile_facts.weight * power(0.5, greatest(extract(epoch from ($2::timestamptz - profile_facts.last_seen)), 0) / 2592000) + 1
					else 1 end), last_seen = $2`, user, now, f.Kind, f.Value, key); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			delete from profile_facts where user_id = $1 and id not in (
				select id from profile_facts where user_id = $1 and (`+faded+`) >= $3 order by (`+faded+`) desc, last_seen desc limit $4)`,
			user, now, profile.Weak, profile.MaxFacts)
		return err
	})
	if err != nil {
		return fmt.Errorf("store: learn: %w", err)
	}
	return nil
}

// Facts are what is known about one person and still counts, strongest first.
func (s *Store) Facts(ctx context.Context, user int64, now time.Time) ([]profile.Fact, error) {
	return query(ctx, s, "facts", pgx.RowToStructByPos[profile.Fact], `
		select id, kind, value, (`+faded+`)::float8, last_seen from profile_facts
		where user_id = $1 and (`+faded+`) >= $3 order by 4 desc, last_seen desc, id`, user, now, profile.Weak)
}

// ForgetFact removes one of the person's facts; 0 removes all.
func (s *Store) ForgetFact(ctx context.Context, user, id int64) error {
	tag, err := s.pool.Exec(ctx, `delete from profile_facts where user_id = $1 and ($2::bigint = 0 or id = $2::bigint)`, user, id)
	if err != nil {
		return fmt.Errorf("store: forget fact: %w", err)
	}
	if id != 0 && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CorrectFact is the person putting one of their facts right.
func (s *Store) CorrectFact(ctx context.Context, user, id int64, value string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `update profile_facts set value = $3, value_key = $4, last_seen = $5, source = 'corrected'
		where user_id = $1 and id = $2`, user, id, value, profile.Key(value), now)
	if err != nil {
		return fmt.Errorf("store: correct fact: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Known counts the facts of each kind for each of users; values stay here.
func (s *Store) Known(ctx context.Context, users []int64) (map[int64]map[string]int, error) {
	type count struct {
		User int64
		Kind string
		N    int
	}
	got, err := query(ctx, s, "known", pgx.RowToStructByPos[count],
		`select user_id, kind, count(*)::int from profile_facts where user_id = any($1) group by 1, 2`, users)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]int{}
	for _, c := range got {
		if out[c.User] == nil {
			out[c.User] = map[string]int{}
		}
		out[c.User][c.Kind] = c.N
	}
	return out, nil
}

// PopularTopics are the news topics at least two people follow, most first:
// counts only, no identities.
func (s *Store) PopularTopics(ctx context.Context, limit int) ([]string, error) {
	return query(ctx, s, "topics", pgx.RowTo[string], `
		select min(value) from profile_facts where kind in ('news_topic', 'interest', 'tech')
		group by value_key having count(distinct user_id) >= 2 order by count(distinct user_id) desc, value_key limit $1`, limit)
}

// SetLearning pauses or resumes learning about a person.
func (s *Store) SetLearning(ctx context.Context, user int64, on bool) error {
	return s.exec(ctx, "learning", `update people set learning = $2 where user_id = $1`, user, on)
}

// TellLearning reports whether the person has not yet been told that Nil
// learns, and marks them told.
func (s *Store) TellLearning(ctx context.Context, user int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `update people set learn_told = true where user_id = $1 and not learn_told`, user)
	if err != nil {
		return false, fmt.Errorf("store: told: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// SetBrief switches a person's daily brief and its hour.
func (s *Store) SetBrief(ctx context.Context, user int64, on bool, hour int) error {
	return s.exec(ctx, "brief", `update people set brief_on = $2, brief_hour = $3 where user_id = $1`, user, on, hour)
}

// Briefing is one person whose daily brief is due.
type Briefing struct {
	Person
	// Since is when the last one was sent, zero for the first.
	Since *time.Time
}

// ClaimBriefs marks up to n briefs of this hour as sent today and returns them,
// each to one caller only. An hour that was missed by more than one is skipped.
func (s *Store) ClaimBriefs(ctx context.Context, day string, hour, n int) ([]Briefing, error) {
	scan := func(row pgx.CollectableRow) (Briefing, error) {
		var b Briefing
		p := &b.Person
		err := row.Scan(&p.ID, &p.Name, &p.Username, &p.Allowed, &p.Blocked, &p.FirstSeen, &p.LastSeen, &p.Answers, &p.Lang, &p.Length,
			&p.Learning, &p.BriefOn, &p.BriefHour, &b.Since)
		return b, err
	}
	return query(ctx, s, "briefs", scan, `
		update people set brief_day = $1::date where user_id in (
			select user_id from people where brief_on and not blocked and brief_day is distinct from $1::date
			  and $2::int - brief_hour between 0 and 1 order by user_id limit $3 for update skip locked)
		returning `+personColumns+`, brief_at`, day, hour, n)
}

// Briefed records when a brief was last sent.
func (s *Store) Briefed(ctx context.Context, user int64, at time.Time) error {
	return s.exec(ctx, "briefed", `update people set brief_at = $2 where user_id = $1`, user, at)
}
