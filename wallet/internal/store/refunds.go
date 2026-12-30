package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

// Operator refunds: money the platform received goes back to the user who paid
// it, as a new balanced transaction. The original is never touched.
//
// Only what reached a revenue account can be refunded, never more than the
// user paid in that transaction, and only when exactly one user paid. Money between users, into the ads escrow or in from the
// chain is not the platform's to give back this way.

// ReasonAdminRefund is the ledger reason of an operator refund.
const ReasonAdminRefund = "admin.refund"

var (
	// ErrRefundsOff: no cap is configured, so nothing can be refunded.
	ErrRefundsOff = errors.New("store: refunds are turned off")
	// ErrNotRefundable: the transaction is not money one user paid the platform.
	ErrNotRefundable = errors.New("store: this transaction cannot be refunded")
	// ErrOverRefund: more than what is left of the original.
	ErrOverRefund = errors.New("store: the amount is more than what is left to refund")
	// ErrOverCap: more than the configured cap allows for one transaction.
	ErrOverCap = errors.New("store: the amount is above the refund cap")
)

// RefundRequest is one refund. Key is made once per button press; repeating it
// returns the first result. Cap is the most that may ever be refunded of one
// original transaction.
type RefundRequest struct {
	Key, OriginalID string
	Minor, Cap      int64
	Actor, Reason   string
	TxID            ledger.TxID
	At              time.Time
}

// Refund is a refund that was made.
type Refund struct {
	TransactionID string
	Minor         int64
	Actor, Reason string
	At            time.Time
}

// RefundState is what an original has taken from its payer and given back.
type RefundState struct {
	Refundable bool
	Received   int64
	Refunded   int64
	Items      []Refund
}

// Available is what may still be refunded under cap.
func (s RefundState) Available(limit int64) int64 {
	if !s.Refundable {
		return 0
	}
	return max(min(s.Received, limit)-s.Refunded, 0)
}

type refundSource struct {
	received       int64 // what the payer paid that reached the platform
	revenue, payer ledger.AccountID
	payerID        int64 // the payer's Telegram id
}

// source reads what a user paid the platform in a transaction and who it was.
func source(ctx context.Context, q querier, id pgtype.UUID) (refundSource, error) {
	var out refundSource
	var reason string
	err := q.QueryRow(ctx, `select reason from transactions where id = $1`, id).Scan(&reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrTxNotFound
	}
	if err != nil {
		return out, fmt.Errorf("store: refund source: %w", err)
	}
	var revenues, payers []string
	var paid int64
	err = q.QueryRow(ctx, `
		select coalesce(sum(e.minor) filter (where e.minor > 0 and e.account_id like 'system:revenue%'), 0)::bigint,
		       coalesce(array_agg(distinct e.account_id) filter (where e.minor > 0 and e.account_id like 'system:revenue%'), '{}'),
		       coalesce(array_agg(distinct a.owner) filter (where e.minor < 0 and a.type in ('user', 'hold')), '{}'),
		       coalesce(-sum(e.minor) filter (where e.minor < 0 and a.type in ('user', 'hold')), 0)::bigint
		  from entries e join accounts a on a.id = e.account_id
		 where e.transaction_id = $1 and e.asset = 'TON'`, id).Scan(&out.received, &revenues, &payers, &paid)
	if err != nil {
		return out, fmt.Errorf("store: refund source: %w", err)
	}
	// A system account may have covered part of it: that part is not the payer's.
	out.received = min(out.received, paid)
	if reason == ReasonAdminRefund || out.received <= 0 || len(revenues) != 1 || len(payers) != 1 {
		return out, ErrNotRefundable
	}
	out.revenue = ledger.AccountID(revenues[0])
	var account string
	err = q.QueryRow(ctx, `select id from accounts where owner = $1 and asset = 'TON' and type = 'user'`, payers[0]).Scan(&account)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotRefundable
	}
	if err != nil {
		return out, fmt.Errorf("store: refund payer: %w", err)
	}
	out.payer = ledger.AccountID(account)
	if out.payerID, err = strconv.ParseInt(payers[0], 10, 64); err != nil || out.payerID <= 0 {
		return out, ErrNotRefundable
	}
	return out, nil
}

// parseUUID reads a transaction id; anything else names no transaction.
func parseUUID(s string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	err := id.Scan(s)
	return id, err == nil && id.Valid
}

func uuidText(id pgtype.UUID) string { return fmt.Sprintf("%x", id.Bytes) }

func refundsOf(ctx context.Context, q querier, id pgtype.UUID) ([]Refund, int64, error) {
	rows, err := q.Query(ctx, `
		select transaction_id::text, minor, actor, reason, created_at
		  from refunds where original_id = $1 order by created_at, transaction_id`, id)
	if err != nil {
		return nil, 0, fmt.Errorf("store: refunds: %w", err)
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Refund])
	if err != nil {
		return nil, 0, fmt.Errorf("store: refunds: %w", err)
	}
	var total int64
	for _, r := range items {
		total += r.Minor
	}
	return items, total, nil
}

// RefundState reads what can be and was refunded of a transaction.
func (s *Store) RefundState(ctx context.Context, originalID string) (RefundState, error) {
	out := RefundState{Items: []Refund{}}
	id, ok := parseUUID(originalID)
	if !ok {
		return out, ErrTxNotFound
	}
	src, err := source(ctx, s.pool, id)
	switch {
	case errors.Is(err, ErrNotRefundable):
		return out, nil
	case err != nil:
		return out, err
	}
	out.Refundable, out.Received = true, src.received
	items, total, err := refundsOf(ctx, s.pool, id)
	if err != nil {
		return out, err
	}
	out.Items, out.Refunded = append(out.Items, items...), total
	return out, nil
}

// Refund pays back part or all of a transaction. Refunds of one original are
// serialized by a lock held to commit, so what is left is read and spent in one
// step. It reports replayed when the key had already done this exact refund.
func (s *Store) Refund(ctx context.Context, r RefundRequest) (Refund, bool, error) {
	var none Refund
	id, ok := parseUUID(r.OriginalID)
	if !ok {
		return none, false, ErrTxNotFound
	}
	if r.Key == "" || r.Actor == "" || r.Reason == "" || r.Minor <= 0 {
		return none, false, fmt.Errorf("store: a refund needs a key, an actor, a reason and an amount")
	}
	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return none, false, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	// Canonical text, so two spellings of one id take the same lock.
	if _, err := dbTx.Exec(ctx, `select pg_advisory_xact_lock(hashtext($1))`, "refund:"+uuidText(id)); err != nil {
		return none, false, fmt.Errorf("store: refund lock: %w", err)
	}

	var done Refund
	var original pgtype.UUID
	err = dbTx.QueryRow(ctx, `
		select original_id, transaction_id::text, minor, actor, reason, created_at
		  from refunds where idempotency_key = $1`, r.Key).
		Scan(&original, &done.TransactionID, &done.Minor, &done.Actor, &done.Reason, &done.At)
	switch {
	case err == nil:
		if original != id || done.Minor != r.Minor || done.Actor != r.Actor || done.Reason != r.Reason {
			return none, false, fmt.Errorf("%w: refund key %q", ErrConflict, r.Key)
		}
		return done, true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return none, false, fmt.Errorf("store: refund replay: %w", err)
	}

	if r.Cap <= 0 {
		return none, false, ErrRefundsOff
	}
	src, err := source(ctx, dbTx, id)
	if err != nil {
		return none, false, err
	}
	_, refunded, err := refundsOf(ctx, dbTx, id)
	if err != nil {
		return none, false, err
	}
	// Written as subtractions so a huge amount cannot wrap around.
	if r.Minor > src.received-refunded {
		return none, false, ErrOverRefund
	}
	if r.Minor > r.Cap-refunded {
		return none, false, ErrOverCap
	}

	back, err := money.New(money.AssetTON, r.Minor)
	if err != nil {
		return none, false, err
	}
	out, err := money.New(money.AssetTON, -r.Minor)
	if err != nil {
		return none, false, err
	}
	res, err := s.postWithin(ctx, dbTx, ledger.Transaction{
		ID: r.TxID, IdempotencyKey: "admin-refund:" + r.Key, Reason: ReasonAdminRefund, CreatedAt: r.At,
		Entries: []ledger.Entry{{Account: src.revenue, Amount: out}, {Account: src.payer, Amount: back}},
	})
	if err != nil {
		return none, false, err
	}
	// The ledger knows this key but the refunds table did not: the same key
	// was used for another original that moved the same money.
	if res.Replayed {
		return none, false, fmt.Errorf("%w: refund key %q", ErrConflict, r.Key)
	}
	done = Refund{TransactionID: string(r.TxID), Minor: r.Minor, Actor: r.Actor, Reason: r.Reason, At: r.At}
	if _, err := dbTx.Exec(ctx, `
		insert into refunds (idempotency_key, original_id, transaction_id, minor, actor, reason, created_at)
		values ($1, $2, $3, $4, $5, $6, $7)`,
		r.Key, id, done.TransactionID, r.Minor, r.Actor, r.Reason, r.At); err != nil {
		return none, false, fmt.Errorf("store: record refund: %w", err)
	}
	// In the refund's own transaction, so neither happens without the other.
	if err := insertRefundNoticeWithin(ctx, dbTx, src.payerID, done); err != nil {
		return none, false, err
	}
	if err := dbTx.Commit(ctx); err != nil {
		return none, false, fmt.Errorf("store: commit: %w", err)
	}
	return done, false, nil
}
