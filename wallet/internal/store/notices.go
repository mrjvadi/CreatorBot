package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Notice kinds.
const (
	NoticeWithdrawSent     = "withdraw_sent"
	NoticeWithdrawRejected = "withdraw_rejected"
	NoticeRefund           = "refund"
)

// Notice outcomes.
const (
	NoticeDelivered = "delivered"
	NoticeRetry     = "retry"
	NoticeDead      = "dead"
)

// ErrNoticeNotFound is an ack for a row that does not exist.
var ErrNoticeNotFound = errors.New("store: notice not found")

// NoticePayload is what a notice says, stored as jsonb.
type NoticePayload struct {
	WithdrawalID int64  `json:"withdrawal_id"`
	AmountMinor  int64  `json:"amount_minor"`
	FeeMinor     int64  `json:"fee_minor"`
	PayoutMinor  int64  `json:"payout_minor"`
	TxHash       string `json:"tx_hash,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// Notice is one outbox row as a claimer sees it.
type Notice struct {
	ID         int64
	TelegramID int64
	Kind       string
	Payload    NoticePayload
	Attempts   int
}

// insertNoticeWithin writes the notice for a decision, inside the decision's
// transaction. The unique dedupe_key makes a repeat harmless.
func insertNoticeWithin(ctx context.Context, q pgx.Tx, w Withdrawal, to string) error {
	kind := NoticeWithdrawSent
	p := NoticePayload{WithdrawalID: w.ID, AmountMinor: w.Amount, FeeMinor: w.Fee, PayoutMinor: w.Payout()}
	if to == WithdrawRejected {
		kind = NoticeWithdrawRejected
		p.Reason = w.RejectReason
	} else {
		p.TxHash = w.TxHash
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("store: encode notice: %w", err)
	}
	if _, err := q.Exec(ctx,
		`insert into user_notices (telegram_id, kind, payload, dedupe_key, created_at)
		 values ($1, $2, $3::jsonb, $4, now())
		 on conflict (dedupe_key) do nothing`,
		w.TelegramID, kind, string(raw), fmt.Sprintf("%s:%d", kind, w.ID)); err != nil {
		return fmt.Errorf("store: write notice for withdrawal %d: %w", w.ID, err)
	}
	return nil
}

// insertRefundNoticeWithin tells the payer that money came back. It carries
// the amount only: the operator's reason and name stay with the operators.
func insertRefundNoticeWithin(ctx context.Context, q pgx.Tx, telegramID int64, r Refund) error {
	raw, err := json.Marshal(NoticePayload{AmountMinor: r.Minor})
	if err != nil {
		return fmt.Errorf("store: encode notice: %w", err)
	}
	if _, err := q.Exec(ctx,
		`insert into user_notices (telegram_id, kind, payload, dedupe_key, created_at)
		 values ($1, $2, $3::jsonb, $4, now())
		 on conflict (dedupe_key) do nothing`,
		telegramID, NoticeRefund, string(raw), NoticeRefund+":"+r.TransactionID); err != nil {
		return fmt.Errorf("store: write refund notice: %w", err)
	}
	return nil
}

// ClaimNotices leases up to limit unfinished rows whose lease has expired to
// the caller for `lease`, counting an attempt on each. FOR UPDATE SKIP LOCKED
// means two claimers running at once get disjoint rows. Rows that have been
// taken maxAttempts times already are given up on (dead) instead of handed
// out again.
func (s *Store) ClaimNotices(ctx context.Context, limit int, now time.Time, lease time.Duration, maxAttempts int) ([]Notice, error) {
	if limit <= 0 {
		limit = 10
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		`update user_notices set delivered_at = $1, outcome = 'dead'
		  where delivered_at is null and attempts >= $2 and (leased_until is null or leased_until <= $1)`,
		now, maxAttempts); err != nil {
		return nil, fmt.Errorf("store: retire notices: %w", err)
	}
	rows, err := tx.Query(ctx,
		`with c as (
		    select id from user_notices
		     where delivered_at is null and (leased_until is null or leased_until <= $1)
		     order by id limit $2
		       for update skip locked)
		 update user_notices n
		    set leased_until = $1::timestamptz + $3::bigint * interval '1 microsecond', attempts = n.attempts + 1
		   from c where n.id = c.id
		 returning n.id, n.telegram_id, n.kind, n.payload, n.attempts`,
		now, limit, lease.Microseconds())
	if err != nil {
		return nil, fmt.Errorf("store: claim notices: %w", err)
	}
	var out []Notice
	for rows.Next() {
		var (
			n   Notice
			raw []byte
		)
		if err := rows.Scan(&n.ID, &n.TelegramID, &n.Kind, &raw, &n.Attempts); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: claim notices: %w", err)
		}
		if err := json.Unmarshal(raw, &n.Payload); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: notice %d payload: %w", n.ID, err)
		}
		out = append(out, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("store: commit: %w", err)
	}
	// the CTE returns in no particular order; give claimers a stable one
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].ID < out[j-1].ID; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// AckNotice settles a row and reports its resulting state: "delivered",
// "dead", or "open" (retry: the lease is cleared so it can be claimed again).
// It is idempotent: a finished row keeps its first outcome. A retry on a row
// that has used its attempts becomes dead.
func (s *Store) AckNotice(ctx context.Context, id int64, outcome string, now time.Time, maxAttempts int) (string, error) {
	switch outcome {
	case NoticeDelivered, NoticeDead, NoticeRetry:
	default:
		return "", fmt.Errorf("store: unknown notice outcome %q", outcome)
	}
	var done, state string
	var attempts int
	err := s.pool.QueryRow(ctx,
		`select coalesce(outcome, ''), attempts from user_notices where id = $1`, id).Scan(&done, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("%w: %d", ErrNoticeNotFound, id)
	}
	if err != nil {
		return "", fmt.Errorf("store: read notice %d: %w", id, err)
	}
	if done != "" {
		return done, nil
	}
	switch outcome {
	case NoticeDelivered, NoticeDead:
		state = outcome
	case NoticeRetry:
		if attempts >= maxAttempts {
			state = NoticeDead
		}
	}
	if state == "" {
		// only clears the lease of a row that is still open
		if _, err := s.pool.Exec(ctx,
			`update user_notices set leased_until = null where id = $1 and delivered_at is null`, id); err != nil {
			return "", fmt.Errorf("store: release notice %d: %w", id, err)
		}
		return "open", nil
	}
	// the first writer wins; a concurrent second ack leaves the row as it is
	if _, err := s.pool.Exec(ctx,
		`update user_notices set delivered_at = $2, outcome = $3 where id = $1 and delivered_at is null`,
		id, now, state); err != nil {
		return "", fmt.Errorf("store: settle notice %d: %w", id, err)
	}
	var final string
	if err := s.pool.QueryRow(ctx, `select outcome from user_notices where id = $1`, id).Scan(&final); err != nil {
		return "", err
	}
	return final, nil
}
