package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Talk is one person's conversation in one chat.
type Talk struct{ Chat, User int64 }

// Turn is one thing said.
type Turn struct {
	ID      int64
	Role    string
	Content string
	Sources []string
}

// AddExchange stores a question and its answer together.
func (s *Store) AddExchange(ctx context.Context, t Talk, question, answer string, sources []string, now time.Time) error {
	if sources == nil {
		sources = []string{}
	}
	return s.exec(ctx, "exchange", `
		with pair as (select gen_random_uuid() as id)
 insert into turns (chat_id,user_id,role,content,sources,created_at,muse_pair)
 select $1::bigint,$2::bigint,v.role,v.content,v.sources,$6::timestamptz,pair.id from pair cross join
 (values ('user',$3::text,'{}'::text[]),('assistant',$4::text,$5::text[])) as v(role,content,sources)`,
		t.Chat, t.User, question, answer, sources, now)
}

// History is the summary of the older part and the turns after it.
func (s *Store) History(ctx context.Context, t Talk) (summary string, turns []Turn, err error) {
	var upto int64
	err = s.pool.QueryRow(ctx, `select content, upto_id from summaries where chat_id = $1 and user_id = $2`, t.Chat, t.User).Scan(&summary, &upto)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, fmt.Errorf("store: summary: %w", err)
	}
	// The newest 60 are more than any budget keeps.
	turns, err = query(ctx, s, "history", func(row pgx.CollectableRow) (Turn, error) {
		var v Turn
		return v, row.Scan(&v.ID, &v.Role, &v.Content, &v.Sources)
	}, `select id, role, content, sources from (
			select id, role, content, sources from turns
			where chat_id = $1 and user_id = $2 and id > $3 order by id desc limit 60) x
		order by id`, t.Chat, t.User, upto)
	return summary, turns, err
}

// Fold replaces the turns up to upto with a summary.
func (s *Store) Fold(ctx context.Context, t Talk, summary string, upto int64, now time.Time) error {
	return s.exec(ctx, "fold", `
		insert into summaries (chat_id, user_id, content, upto_id, updated_at) values ($1, $2, $3, $4, $5)
		on conflict (chat_id, user_id) do update set content = excluded.content, upto_id = excluded.upto_id, updated_at = excluded.updated_at`,
		t.Chat, t.User, summary, upto, now)
}

// Forget removes one conversation.
func (s *Store) Forget(ctx context.Context, t Talk) error {
	if err := s.exec(ctx, "forget ambient", `delete from muse_ambient where chat_id = $1 and user_id = $2`, t.Chat, t.User); err != nil {
		return err
	}
	err := s.exec(ctx, "forget turns", `delete from turns where chat_id = $1 and user_id = $2`, t.Chat, t.User)
	if err != nil {
		return err
	}
	if err := s.exec(ctx, "forget answers", `delete from answers where chat_id = $1 and user_id = $2`, t.Chat, t.User); err != nil {
		return err
	}
	return s.exec(ctx, "forget summary", `delete from summaries where chat_id = $1 and user_id = $2`, t.Chat, t.User)
}

// Prune deletes talk older than the days kept, and old update ids and runs.
func (s *Store) Prune(ctx context.Context, historyDays int, now time.Time) error {
	cut := now.AddDate(0, 0, -historyDays)
	for _, step := range []struct {
		sql string
		at  time.Time
	}{
		{`delete from muse_ambient where created_at < $1`, now.AddDate(0, 0, -7)},
		{`delete from turns where created_at < $1`, cut},
		// A summary still holds words of turns that are gone.
		{`delete from summaries where updated_at < $1`, cut},
		{`delete from seen_updates where at < $1`, now.Add(-48 * time.Hour)},
		{`delete from runs where started_at < $1`, now.AddDate(0, 0, -90)},
		// A button of an older answer says that it is gone.
		{`delete from answers where created_at < $1`, now.AddDate(0, 0, -30)},
	} {
		if err := s.exec(ctx, "prune", step.sql, step.at); err != nil {
			return err
		}
	}
	return nil
}
