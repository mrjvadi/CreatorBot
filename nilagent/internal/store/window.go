package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrFiveHourLimit means the person's five-hour allowance is spent.
var ErrFiveHourLimit = errors.New("store: five-hour limit reached")

// spendWindow runs within the same transaction as the other quota counters.
// The conditional update locks the person's row and prevents concurrent chats
// from sharing the last place. Denied reservations are rolled back by callers.
func spendWindow(ctx context.Context, tx pgx.Tx, user int64, limit int, now time.Time) error {
	if limit == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `update people set
 five_hour_count = case when five_hour_started > $2::timestamptz - interval '5 hours' then five_hour_count + 1 else 1 end,
 five_hour_started = case when five_hour_started > $2::timestamptz - interval '5 hours' then five_hour_started else $2::timestamptz end
 where user_id = $1 and (five_hour_started is null or five_hour_started <= $2::timestamptz - interval '5 hours' or five_hour_count < $3)`, user, now, limit)
	if err != nil {
		return fmt.Errorf("store: five-hour quota: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrFiveHourLimit
	}
	return nil
}
