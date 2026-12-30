package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Person is someone who wrote to the agent, or whom an operator listed.
type Person struct {
	ID        int64
	Name      string
	Username  string
	Allowed   bool
	Blocked   bool
	FirstSeen *time.Time
	LastSeen  *time.Time
	Answers   int64
	Lang      string // the screens' language they chose; "" none
	Length    string // the answer length they chose; "" normal
	// Learning is false when the person paused it.
	Learning  bool
	BriefOn   bool
	BriefHour int
}

const personColumns = `user_id, name, username, allowed, blocked, first_seen, last_seen, answers, lang, answer_length,
	learning, brief_on, brief_hour`

func scanPerson(row pgx.CollectableRow) (Person, error) {
	var p Person
	err := row.Scan(&p.ID, &p.Name, &p.Username, &p.Allowed, &p.Blocked, &p.FirstSeen, &p.LastSeen, &p.Answers, &p.Lang, &p.Length,
		&p.Learning, &p.BriefOn, &p.BriefHour)
	return p, err
}

// Seen records that a person wrote and returns their row.
func (s *Store) Seen(ctx context.Context, id int64, name, username string, now time.Time) (Person, error) {
	got, err := query(ctx, s, "seen", scanPerson, `
		insert into people (user_id, name, username, first_seen, last_seen) values ($1, $2, $3, $4, $4)
		on conflict (user_id) do update set
			name = case when people.name = '' then excluded.name else people.name end,
			username = excluded.username,
			first_seen = coalesce(people.first_seen, excluded.first_seen),
			last_seen = excluded.last_seen
		returning `+personColumns, id, name, username, now)
	if err != nil || len(got) == 0 {
		return Person{}, errors.Join(ErrNotFound, err)
	}
	return got[0], nil
}

// Person reads one row.
func (s *Store) Person(ctx context.Context, id int64) (Person, error) {
	got, err := query(ctx, s, "person", scanPerson, `select `+personColumns+` from people where user_id = $1`, id)
	if err != nil {
		return Person{}, err
	}
	if len(got) == 0 {
		return Person{}, ErrNotFound
	}
	return got[0], nil
}

// People is a page of people, the latest first, and how many there are.
func (s *Store) People(ctx context.Context, limit, offset int) ([]Person, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from people`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: people: %w", err)
	}
	got, err := query(ctx, s, "people", scanPerson, `select `+personColumns+`
		from people order by last_seen desc nulls last, user_id limit $1 offset $2`, limit, offset)
	return got, total, err
}

// Change is what an operator sets on a person; a nil field stays.
type Change struct {
	Allowed, Blocked *bool
	Name             *string
}

// Set applies c, creating the row, so an id can be listed before its first
// message.
func (s *Store) Set(ctx context.Context, id int64, c Change) error {
	return s.exec(ctx, "change person", `
		insert into people (user_id, allowed, blocked, name)
		values ($1, coalesce($2, false), coalesce($3, false), coalesce($4, ''))
		on conflict (user_id) do update set
			allowed = coalesce($2, people.allowed),
			blocked = coalesce($3, people.blocked),
			name = coalesce($4, people.name)`, id, c.Allowed, c.Blocked, c.Name)
}

// Choose stores a person's screen language and answer length.
func (s *Store) Choose(ctx context.Context, id int64, lang, length string) error {
	return s.exec(ctx, "choice", `update people set lang = $2, answer_length = $3 where user_id = $1`, id, lang, length)
}

// Spend counts one of today's messages against limit (0: none) and reports
// whether there was room. It is one statement, so two messages at once cannot
// share the last place.
func (s *Store) Spend(ctx context.Context, id int64, day string, limit int) (bool, error) {
	return s.SpendWithWindow(ctx, id, day, limit, 0, time.Time{})
}

// SpendWithWindow reserves both quotas together. A five-hour window starts on
// the first accepted question; its counter is shared across all chats.
func (s *Store) SpendWithWindow(ctx context.Context, id int64, day string, limit, windowLimit int, now time.Time) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("store: spend: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := spendWindow(ctx, tx, id, windowLimit, now); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
 update people set day_count = case when day = $2::date then day_count + 1 else 1 end, day = $2::date
 where user_id = $1 and ($3::int = 0 or day is distinct from $2::date or day_count < $3::int)`, id, day, limit)
	if err != nil {
		return false, fmt.Errorf("store: spend: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	return true, tx.Commit(ctx)
}

// Answered counts one answer the person got.
func (s *Store) Answered(ctx context.Context, id int64) error {
	return s.exec(ctx, "answered", `update people set answers = answers + 1 where user_id = $1`, id)
}

// TellStranger reports whether a stranger has not yet had today's line, and
// marks it given.
func (s *Store) TellStranger(ctx context.Context, id int64, day string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `update people set stranger_told = $2::date where user_id = $1 and stranger_told is distinct from $2::date`, id, day)
	if err != nil {
		return false, fmt.Errorf("store: stranger: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Erase removes everything a person said, asked to be remembered or set.
func (s *Store) Erase(ctx context.Context, id int64) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, sql := range []string{
			`delete from muse_ambient where user_id = $1`, `delete from turns where user_id = $1`, `delete from summaries where user_id = $1`,
			`delete from memories where user_id = $1`, `delete from reminders where user_id = $1`,
			`delete from profile_facts where user_id = $1`,
			`delete from requests where user_id = $1`, `update requests set created_by = 0 where created_by = $1`,
			`update people set learning = true, learn_told = false, brief_on = false, brief_hour = 9, brief_day = null, brief_at = null
				where user_id = $1`,
		} {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: erase: %w", err)
	}
	return nil
}
