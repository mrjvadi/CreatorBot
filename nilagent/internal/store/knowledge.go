package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/nilagent/internal/bank"
)

const entryColumns = `id, kind, subject, question, question_key, answer, lang, verdict, correct_text, sources, history,
	confidence::float8, learned_at, checked_at, expires_at, changed_at, hits, locked, topic, keywords, wordings, next, more, shown`

func scanEntry(row pgx.CollectableRow) (bank.Entry, error) {
	var e bank.Entry
	var sources, history []byte
	err := row.Scan(&e.ID, &e.Kind, &e.Subject, &e.Question, &e.Key, &e.Answer, &e.Lang, &e.Verdict, &e.CorrectText, &sources, &history,
		&e.Confidence, &e.LearnedAt, &e.CheckedAt, &e.ExpiresAt, &e.ChangedAt, &e.Hits, &e.Locked,
		&e.Topic, &e.Keywords, &e.Wordings, &e.Next, &e.More, &e.Shown)
	if err != nil {
		return e, err
	}
	if err := json.Unmarshal(sources, &e.Sources); err != nil {
		return e, fmt.Errorf("sources: %w", err)
	}
	if err := json.Unmarshal(history, &e.History); err != nil {
		return e, fmt.Errorf("history: %w", err)
	}
	return e, nil
}

// Similar are the entries whose question looks like key, closest first.
func (s *Store) Similar(ctx context.Context, key, lang string) ([]bank.Entry, error) {
	return query(ctx, s, "similar", scanEntry, `select `+entryColumns+` from knowledge
		where lang = $2 and question_key % $1 order by similarity(question_key, $1) desc, checked_at desc limit 10`, key, lang)
}

// Entry reads one entry.
func (s *Store) Entry(ctx context.Context, id int64) (bank.Entry, error) {
	got, err := query(ctx, s, "entry", scanEntry, `select `+entryColumns+` from knowledge where id = $1`, id)
	if err != nil {
		return bank.Entry{}, err
	}
	if len(got) == 0 {
		return bank.Entry{}, ErrNotFound
	}
	return got[0], nil
}

// SaveEntry inserts an entry without an id, else replaces it, and returns the
// id.
func (s *Store) SaveEntry(ctx context.Context, e bank.Entry) (int64, error) {
	if e.Sources == nil {
		e.Sources = []bank.Source{}
	}
	if e.History == nil {
		e.History = []bank.Old{}
	}
	sources, err := json.Marshal(e.Sources)
	if err != nil {
		return 0, fmt.Errorf("store: entry: %w", err)
	}
	history, err := json.Marshal(e.History)
	if err != nil {
		return 0, fmt.Errorf("store: entry: %w", err)
	}
	args := []any{e.Kind, e.Subject, e.Question, e.Key, e.Answer, e.Lang, e.Verdict, e.CorrectText, sources, history,
		e.Confidence, e.LearnedAt, e.CheckedAt, e.ExpiresAt, e.ChangedAt, e.Locked,
		e.Topic, list(e.Keywords), list(e.Wordings), list(e.Next), e.More, e.Shown}
	sql := `insert into knowledge (kind, subject, question, question_key, answer, lang, verdict, correct_text, sources, history,
		confidence, learned_at, checked_at, expires_at, changed_at, locked, topic, keywords, wordings, next, more, shown)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22) returning id`
	if e.ID != 0 {
		sql = `update knowledge set kind = $1, subject = $2, question = $3, question_key = $4, answer = $5, lang = $6, verdict = $7,
			correct_text = $8, sources = $9, history = $10, confidence = $11, learned_at = $12, checked_at = $13, expires_at = $14,
			changed_at = $15, locked = $16, topic = $17, keywords = $18, wordings = $19, next = $20, more = $21, shown = $22
			where id = $23 returning id`
		args = append(args, e.ID)
	}
	var id int64
	if err := s.pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
		return 0, fmt.Errorf("store: save entry: %w", err)
	}
	return id, nil
}

func list(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// maxWordings is how many other ways of asking one entry remembers.
const maxWordings = 30

// Candidates are the entries that may answer a question: close in spelling,
// sharing a keyword, or asked this way before.
func (s *Store) Candidates(ctx context.Context, key string, words []string, lang string) ([]bank.Entry, error) {
	return query(ctx, s, "candidates", scanEntry, `select `+entryColumns+` from knowledge
		where lang = $3 and (question_key % $1 or $1 = any(wordings) or question_key = $1 or keywords && $2)
		order by (question_key = $1 or $1 = any(wordings)) desc, similarity(question_key, $1) desc, checked_at desc limit 30`,
		key, list(words), lang)
}

// AddWording remembers another way an entry was asked, so that the model is
// asked about it once.
func (s *Store) AddWording(ctx context.Context, id int64, key string) error {
	return s.exec(ctx, "wording", `update knowledge set wordings = array_append(wordings, $2)
		where id = $1 and question_key <> $2 and not $2 = any(wordings) and cardinality(wordings) < $3`, id, key, maxWordings)
}

// EntryFilter narrows the list of the panel; empty fields do not.
type EntryFilter struct {
	Text, Kind, Age string // Age is "fresh" or "stale"
	Now             time.Time
	Limit, Offset   int
}

// Entries is a page of entries, the last checked first, and how many match.
func (s *Store) Entries(ctx context.Context, f EntryFilter) ([]bank.Entry, int, error) {
	where := ` where ($1 = '' or position(lower($1) in lower(question || ' ' || subject || ' ' || answer || ' ' || topic || ' ' || array_to_string(keywords, ' '))) > 0)
		and ($2 = '' or kind = $2)
		and ($3 = '' or (locked or expires_at > $4) = ($3 = 'fresh'))`
	args := []any{f.Text, f.Kind, f.Age, f.Now}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from knowledge`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: entries: %w", err)
	}
	got, err := query(ctx, s, "entries", scanEntry, `select `+entryColumns+` from knowledge`+where+`
		order by checked_at desc, id desc limit $5 offset $6`, append(args, f.Limit, f.Offset)...)
	return got, total, err
}

// DeleteEntry removes one entry.
func (s *Store) DeleteEntry(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `delete from knowledge where id = $1`, id)
	if err != nil {
		return fmt.Errorf("store: delete entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Hit counts an answer given from the entry.
func (s *Store) Hit(ctx context.Context, id int64, day string) error {
	if err := s.exec(ctx, "hit", `update knowledge set hits = hits + 1 where id = $1`, id); err != nil {
		return err
	}
	return s.Count(ctx, day, 1, 0, 0)
}

// ExpiringEntries are unlocked entries that stop holding before the deadline,
// most asked first.
func (s *Store) ExpiringEntries(ctx context.Context, before time.Time, limit int) ([]bank.Entry, error) {
	return query(ctx, s, "expiring", scanEntry, `select `+entryColumns+` from knowledge
		where not locked and expires_at < $1 and hits > 0 and kind not in ('news', 'weather', 'sport', 'schedule', 'event') order by hits desc, expires_at limit $2`, before, limit)
}

// Usage is what the bank did on one day.
type Usage struct{ Answered, Learned, Refreshed, Calls int }

// Count adds to the day's numbers.
func (s *Store) Count(ctx context.Context, day string, answered, learned, refreshed int) error {
	return s.exec(ctx, "usage", `
		insert into knowledge_usage (day, answered, learned, refreshed) values ($1::date, $2, $3, $4)
		on conflict (day) do update set answered = knowledge_usage.answered + $2, learned = knowledge_usage.learned + $3,
			refreshed = knowledge_usage.refreshed + $4`, day, answered, learned, refreshed)
}

// Usage reads the day's numbers.
func (s *Store) Usage(ctx context.Context, day string) (Usage, error) {
	got, err := query(ctx, s, "usage", pgx.RowToStructByPos[Usage],
		`select answered::int, learned::int, refreshed::int, calls::int from knowledge_usage where day = $1::date`, day)
	if err != nil || len(got) == 0 {
		return Usage{}, err
	}
	return got[0], nil
}

// TakeCalls reserves n of the day's model calls for refreshing, when there is
// room under max.
func (s *Store) TakeCalls(ctx context.Context, day string, n, max int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		insert into knowledge_usage (day, calls) select $1::date, $2::bigint where $2::bigint <= $3::bigint
		on conflict (day) do update set calls = knowledge_usage.calls + $2 where knowledge_usage.calls + $2 <= $3`, day, n, max)
	if err != nil {
		return false, fmt.Errorf("store: calls: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
