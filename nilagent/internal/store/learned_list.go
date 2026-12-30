package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/nilagent/internal/learned"
)

// LearnedRow is one entry as the panel lists it.
type LearnedRow struct {
	learned.Entry
	Phrases []string
}

// ListLearned pages through what is remembered, the most used first; q looks in
// the wordings, the intent and the answers.
func (s *Store) ListLearned(ctx context.Context, q, class string, limit, offset int) ([]LearnedRow, int, error) {
	const where = ` from learned l where l.class in ('talk', 'live') and ($2 = '' or l.class = $2)
		and (l.class <> 'live' or l.data->>'tool' is not null)
		and ($1 = '' or l.intent ilike $1 or l.data::text ilike $1
		or exists (select 1 from learned_phrases p where p.learned_id = l.id and p.phrase ilike $1))`
	like := ""
	if q != "" {
		like = "%" + escapeLike(q) + "%"
	}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*)`+where, like, class).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: list learned: %w", err)
	}
	entries, err := query(ctx, s, "list learned", scanLearned,
		`select `+learnedColumns+where+` order by l.uses desc, l.id desc limit $3 offset $4`, like, class, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out := make([]LearnedRow, 0, len(entries))
	for _, e := range entries {
		rows, err := s.pool.Query(ctx, `select phrase from learned_phrases where learned_id = $1 and left(phrase, 1) <> '#'
			order by last_used desc, phrase limit 30`, e.ID)
		if err != nil {
			return nil, 0, fmt.Errorf("store: list learned: %w", err)
		}
		phrases, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, 0, fmt.Errorf("store: list learned: %w", err)
		}
		out = append(out, LearnedRow{Entry: e, Phrases: slices.Clip(phrases)})
	}
	return out, total, nil
}

// escapeLike keeps what was typed from being a pattern.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
