package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/nilagent/internal/learned"
)

const learnedColumns = `l.id, l.class, l.intent, l.style, l.data, l.expires_at, l.uses, l.last_used, l.created_at`

func scanLearned(row pgx.CollectableRow) (learned.Entry, error) {
	var e learned.Entry
	var doc []byte
	var expires *time.Time
	if err := row.Scan(&e.ID, &e.Class, &e.Intent, &e.Style, &doc, &expires, &e.Uses, &e.LastUsed, &e.Created); err != nil {
		return e, err
	}
	if expires != nil {
		e.Expires = *expires
	}
	return e, json.Unmarshal(doc, &e.Data)
}

// Recall finds what a message was learned as: by one of its spellings, in one
// of the styles. It reports the spelling that matched.
func (s *Store) Recall(ctx context.Context, spellings, styles []string, now time.Time) (learned.Entry, string, bool, error) {
	cacheKey := fmt.Sprintf("%q %q", spellings, styles)
	if hit, ok := s.memory.get(cacheKey, now); ok {
		return hit.entry, hit.phrase, true, nil
	}
	var phrase string
	err := s.pool.QueryRow(ctx, `select p.phrase from learned_phrases p join learned l on l.id = p.learned_id
		where p.phrase = any($1) and p.style = any($2) and (l.expires_at is null or l.expires_at > $3)
		order by array_position($1, p.phrase), array_position($2, p.style) limit 1`, spellings, styles, now).Scan(&phrase)
	if errors.Is(err, pgx.ErrNoRows) {
		return learned.Entry{}, "", false, nil
	}
	if err != nil {
		return learned.Entry{}, "", false, fmt.Errorf("store: recall: %w", err)
	}
	e, ok, err := s.learnedByPhrase(ctx, phrase, styles)
	if err == nil && ok {
		s.memory.put(cacheKey, remembered{entry: e, phrase: phrase}, now)
	}
	return e, phrase, ok, err
}

func (s *Store) learnedByPhrase(ctx context.Context, phrase string, styles []string) (learned.Entry, bool, error) {
	list, err := query(ctx, s, "learned", scanLearned, `select `+learnedColumns+` from learned l join learned_phrases p on p.learned_id = l.id
		where p.phrase = $1 and p.style = any($2) and l.class <> 'fact' order by array_position($2, p.style) limit 1`, phrase, styles)
	if err != nil || len(list) == 0 {
		return learned.Entry{}, false, err
	}
	return list[0], true, nil
}

// likeness is how close two wordings of small talk must be; in doubt the model
// is asked.
const likeness = 0.72

// Near finds small talk worded almost like key.
func (s *Store) Near(ctx context.Context, key string, styles []string) (learned.Entry, string, bool, error) {
	rows, err := s.pool.Query(ctx, `select p.phrase from learned_phrases p join learned l on l.id = p.learned_id
		where l.class = 'talk' and p.style = any($2) and p.phrase % $1 and similarity(p.phrase, $1) >= $3
		order by similarity(p.phrase, $1) desc limit 5`, key, styles, likeness)
	if err != nil {
		return learned.Entry{}, "", false, fmt.Errorf("store: near: %w", err)
	}
	near, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return learned.Entry{}, "", false, fmt.Errorf("store: near: %w", err)
	}
	i := slices.IndexFunc(near, func(p string) bool { return learned.Alike(key, p) })
	if i < 0 {
		return learned.Entry{}, "", false, nil
	}
	e, ok, err := s.learnedByPhrase(ctx, near[i], styles)
	return e, near[i], ok, err
}

// Used counts an answer from memory.
func (s *Store) Used(ctx context.Context, id int64, phrase string, now time.Time) error {
	return s.exec(ctx, "learned used", `with e as (update learned set uses = uses + 1, last_used = $3 where id = $1)
		update learned_phrases set last_used = $3 where learned_id = $1 and phrase = $2`, id, phrase, now)
}

// Keep stores a lesson under the spellings. Small talk of a meaning already
// known only gains the wordings, and the classes that keep nothing share one row.
func (s *Store) Keep(ctx context.Context, e learned.Entry, spellings []string) (learned.Entry, error) {
	defer s.memory.clear()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('learned'))`); err != nil {
			return err
		}
		id, err := known(ctx, tx, e)
		if err != nil {
			return err
		}
		if id == 0 {
			if e.Class == learned.Talk && len(e.Data.Answers) == 0 && e.Data.Rude == 0 {
				return learned.ErrUnusable
			}
			if id, err = insertLearned(ctx, tx, e); err != nil {
				return err
			}
		}
		e.ID = id
		for _, p := range spellings {
			// A wording already learned keeps what it was learned as.
			if _, err := tx.Exec(ctx, `insert into learned_phrases (phrase, style, learned_id, last_used) values ($1, $2, $3, $4)
				on conflict do nothing`, p, e.Style, id, e.Created); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, learned.ErrUnusable) {
		err = fmt.Errorf("store: keep learned: %w", err)
	}
	return e, err
}

// known is the row a lesson joins, 0 when it needs its own.
func known(ctx context.Context, tx pgx.Tx, e learned.Entry) (int64, error) {
	shared := e.Class == learned.Personal || e.Class == learned.Unsafe || e.Class == learned.Live && e.Data.Tool == ""
	if !shared && (e.Class != learned.Talk || e.Intent == "") {
		return 0, nil
	}
	intent := e.Intent
	if shared {
		intent = ""
	}
	var id int64
	err := tx.QueryRow(ctx, `select id from learned where class = $1 and intent = $2 and style = $3 and data->>'tool' is null
		order by id limit 1`, e.Class, intent, e.Style).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func insertLearned(ctx context.Context, tx pgx.Tx, e learned.Entry) (int64, error) {
	if e.Class == learned.Personal || e.Class == learned.Unsafe || e.Class == learned.Live && e.Data.Tool == "" {
		e.Intent, e.Data = "", learned.Data{}
	}
	doc, err := json.Marshal(e.Data)
	if err != nil {
		return 0, err
	}
	var expires *time.Time
	if !e.Expires.IsZero() {
		expires = &e.Expires
	}
	var id int64
	err = tx.QueryRow(ctx, `insert into learned (class, intent, style, data, expires_at, last_used, created_at)
		values ($1, $2, $3, $4, $5, $6, $6) returning id`, e.Class, e.Intent, e.Style, doc, expires, e.Created).Scan(&id)
	return id, err
}

// SetData changes what a meaning is answered with.
func (s *Store) SetData(ctx context.Context, id int64, d learned.Data) error {
	defer s.memory.clear()
	doc, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("store: learned data: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `update learned set data = $2 where id = $1`, id, doc)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: learned data: %w", err)
	}
	return nil
}

// Learned is one entry by id.
func (s *Store) Learned(ctx context.Context, id int64) (learned.Entry, error) {
	list, err := query(ctx, s, "learned", scanLearned, `select `+learnedColumns+` from learned l where id = $1`, id)
	if err != nil {
		return learned.Entry{}, err
	}
	if len(list) == 0 {
		return learned.Entry{}, ErrNotFound
	}
	return list[0], nil
}

// DropLearned removes an entry and its wordings; 0 removes everything learned.
func (s *Store) DropLearned(ctx context.Context, id int64) error {
	defer s.memory.clear()
	tag, err := s.pool.Exec(ctx, `delete from learned where id = $1 or $1 = 0`, id)
	if err != nil {
		return fmt.Errorf("store: forget learned: %w", err)
	}
	if tag.RowsAffected() == 0 && id != 0 {
		return ErrNotFound
	}
	return nil
}

// Intents are the meanings of small talk already known.
func (s *Store) Intents(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `select intent from learned where class = 'talk' and intent <> ''
		group by intent order by sum(uses) desc, intent limit 80`)
	if err != nil {
		return nil, fmt.Errorf("store: intents: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SpendLesson counts one learning call against the day's limit.
func (s *Store) SpendLesson(ctx context.Context, day string, limit int) (bool, error) {
	if limit <= 0 {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `insert into learned_days (day, calls) values ($1, 1)
		on conflict (day) do update set calls = learned_days.calls + 1 where learned_days.calls < $2`, day, limit)
	if err != nil {
		return false, fmt.Errorf("store: learning limit: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// CountAnswered counts a message answered from memory.
func (s *Store) CountAnswered(ctx context.Context, day string) error {
	return s.exec(ctx, "count answered", `insert into learned_days (day, answered) values ($1, 1)
		on conflict (day) do update set answered = learned_days.answered + 1`, day)
}

// CountProbe counts an attempt at the secrets turned away by code.
func (s *Store) CountProbe(ctx context.Context, day string) error {
	return s.exec(ctx, "count probe", `insert into learned_days (day, probes) values ($1, 1)
		on conflict (day) do update set probes = learned_days.probes + 1`, day)
}

// LearnedCounts are messages answered from memory, learning calls made and
// attempts at the secrets turned away.
type LearnedCounts struct {
	Answered int64 `json:"answered"`
	Calls    int64 `json:"learning_calls"`
	Probes   int64 `json:"probes"`
}

// Counts sums the days from since on.
func (s *Store) Counts(ctx context.Context, since string) (LearnedCounts, error) {
	var c LearnedCounts
	err := s.pool.QueryRow(ctx, `select coalesce(sum(answered), 0), coalesce(sum(calls), 0), coalesce(sum(probes), 0) from learned_days where day >= $1`, since).
		Scan(&c.Answered, &c.Calls, &c.Probes)
	if err != nil {
		return c, fmt.Errorf("store: learned counts: %w", err)
	}
	return c, nil
}

// PruneLearned removes what expired or went unused, and keeps the number of
// wordings bounded.
func (s *Store) PruneLearned(ctx context.Context, now time.Time) error {
	defer s.memory.clear()
	old := now.Add(-learned.Unused)
	if err := s.exec(ctx, "prune learned", `delete from learned where expires_at <= $1`, now); err != nil {
		return err
	}
	if err := s.exec(ctx, "prune wordings", `delete from learned_phrases where last_used < $1`, old); err != nil {
		return err
	}
	if err := s.exec(ctx, "bound wordings", `delete from learned_phrases where (phrase, style) in
		(select phrase, style from learned_phrases order by last_used desc offset $1)`, learned.MaxRows); err != nil {
		return err
	}
	return s.exec(ctx, "prune empty", `delete from learned l where not exists (select 1 from learned_phrases p where p.learned_id = l.id)`)
}

// ModelSteps are the model calls answers took since a moment.
func (s *Store) ModelSteps(ctx context.Context, since time.Time) (int64, error) {
	var n int64
	if err := s.pool.QueryRow(ctx, `select coalesce(sum(steps), 0) from runs where started_at >= $1`, since).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: model calls: %w", err)
	}
	return n, nil
}
