package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/groupwatch/internal/features"
)

// DayLayout formats a calendar day for the database.
const DayLayout = "2006-01-02"

// HashWindow is how long text hashes are kept.
const HashWindow = 48 * time.Hour

// Segment is what one flush of the accumulator stores: the Summary and how
// many messages each sender wrote in it. No text, no message ids.
type Segment struct {
	ChatID  int64
	Day     string
	Summary features.Summary
	Senders map[int64]int
	Hashes  []uint64
}

// SaveSegment stores a segment, the senders' counts and the hashes in one transaction.
func (s *Store) SaveSegment(ctx context.Context, seg Segment, now time.Time) error {
	sum := seg.Summary
	sum.SenderMessages = nil // rebuilt from day_senders; keeps the row small
	raw, err := json.Marshal(sum)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("save segment", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `insert into segments (chat_id, day, summary) values ($1,$2,$3)`, seg.ChatID, seg.Day, raw); err != nil {
		return wrap("save segment", err)
	}
	b := &pgx.Batch{}
	for user, n := range seg.Senders {
		b.Queue(`insert into day_senders (chat_id, day, user_id, msgs) values ($1,$2,$3,$4)
			on conflict (chat_id, day, user_id) do update set msgs = day_senders.msgs + excluded.msgs`, seg.ChatID, seg.Day, user, n)
	}
	if len(seg.Hashes) > 0 {
		hs := make([]int64, len(seg.Hashes))
		for i, h := range seg.Hashes {
			hs[i] = int64(h) //nolint:gosec // a bit pattern, not a quantity
		}
		b.Queue(`insert into text_hashes (chat_id, hash, seen_at) select $1, unnest($2::bigint[]), $3
			on conflict (chat_id, hash) do update set seen_at = excluded.seen_at`, seg.ChatID, hs, now)
	}
	res := tx.SendBatch(ctx, b)
	for i := 0; i < b.Len(); i++ {
		if _, err := res.Exec(); err != nil {
			_ = res.Close()
			return wrap("save segment", err)
		}
	}
	if err := res.Close(); err != nil {
		return wrap("save segment", err)
	}
	return wrap("save segment", tx.Commit(ctx))
}

// RecentHashes returns the text hashes of the last 48 hours.
func (s *Store) RecentHashes(ctx context.Context, chatID int64, now time.Time) ([]uint64, error) {
	rows, err := s.pool.Query(ctx, `select hash from text_hashes where chat_id=$1 and seen_at > $2`, chatID, now.Add(-HashWindow))
	if err != nil {
		return nil, wrap("recent hashes", err)
	}
	defer rows.Close()
	var out []uint64
	for rows.Next() {
		var h int64
		if err := rows.Scan(&h); err != nil {
			return nil, wrap("recent hashes", err)
		}
		out = append(out, uint64(h)) //nolint:gosec // a bit pattern
	}
	return out, wrap("recent hashes", rows.Err())
}

// PruneHashes drops hashes older than the window.
func (s *Store) PruneHashes(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, `delete from text_hashes where seen_at <= $1`, now.Add(-HashWindow))
	return wrap("prune hashes", err)
}

// Segments returns the stored summaries of the days from..to (inclusive).
func (s *Store) Segments(ctx context.Context, chatID int64, from, to string) ([]features.Summary, error) {
	rows, err := s.pool.Query(ctx, `select summary from segments where chat_id=$1 and day between $2 and $3 order by id`, chatID, from, to)
	if err != nil {
		return nil, wrap("segments", err)
	}
	defer rows.Close()
	var out []features.Summary
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, wrap("segments", err)
		}
		var sum features.Summary
		if err := json.Unmarshal(raw, &sum); err != nil {
			return nil, err
		}
		out = append(out, sum)
	}
	return out, wrap("segments", rows.Err())
}

// SenderTotals is messages per distinct sender over the days from..to.
func (s *Store) SenderTotals(ctx context.Context, chatID int64, from, to string) ([]int, error) {
	rows, err := s.pool.Query(ctx, `select sum(msgs)::int from day_senders where chat_id=$1 and day between $2 and $3 group by user_id`, chatID, from, to)
	if err != nil {
		return nil, wrap("sender totals", err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, wrap("sender totals", err)
		}
		out = append(out, n)
	}
	return out, wrap("sender totals", rows.Err())
}
