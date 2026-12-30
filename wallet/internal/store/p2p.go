package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

// ErrDailyCapExceeded reports a transfer that would take its sender over the
// day's P2P limit.
var ErrDailyCapExceeded = errors.New("store: daily transfer cap exceeded")

// P2PTransfer posts a user-to-user transfer and consumes the sender's daily
// cap in ONE database transaction.
//
// Why one transaction: if the cap were checked and then the transfer posted in
// two steps, two concurrent transfers could both read "room left" and both go
// through. Here the ledger posting locks the sender's balance row first, and
// the cap is then consumed by a single conditional upsert,
//
//	used_minor + amount <= cap
//
// evaluated by the database under the row lock, so the second of two racing
// transfers sees the first one's consumption. If the cap refuses, the whole
// transaction (posting included) rolls back: a refused transfer moves nothing
// and consumes nothing.
//
// An idempotent replay (the key was honoured before) is detected by the
// posting, and the cap is NOT touched: retrying a timed-out request can never
// eat the sender's allowance a second time.
//
// day is the UTC calendar day the caller derived from its injected clock.
// It returns the id of the posted transaction (the original one on a replay),
// whether this was a replay and the sender's usage for the day after the call.
func (s *Store) P2PTransfer(ctx context.Context, tx ledger.Transaction, sender int64, day time.Time,
	amount money.Positive, capMinor int64) (posted ledger.TxID, replayed bool, usedAfter int64, err error) {

	if sender <= 0 {
		return "", false, 0, fmt.Errorf("store: p2p sender must be a positive id")
	}
	if capMinor <= 0 {
		return "", false, 0, fmt.Errorf("store: p2p cap must be positive")
	}
	if err := amount.Validate(); err != nil {
		return "", false, 0, err
	}
	if tx.CreatedAt.IsZero() {
		tx.CreatedAt = time.Now().UTC()
	}
	dayText := day.UTC().Format("2006-01-02")

	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", false, 0, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	res, err := s.postWithin(ctx, dbTx, tx)
	if err != nil {
		return "", false, 0, err
	}

	if res.Replayed {
		used, err := p2pUsedWithin(ctx, dbTx, sender, dayText)
		if err != nil {
			return "", false, 0, err
		}
		if err := dbTx.Commit(ctx); err != nil {
			return "", false, 0, fmt.Errorf("store: commit: %w", err)
		}
		return res.Transaction.ID, true, used, nil
	}

	err = dbTx.QueryRow(ctx,
		`insert into p2p_daily_usage (telegram_id, day, used_minor, updated_at)
		 select $1::bigint, $2::date, $3::bigint, $5::timestamptz where $3::bigint <= $4::bigint
		 on conflict (telegram_id, day) do update
		    set used_minor = p2p_daily_usage.used_minor + excluded.used_minor,
		        updated_at = excluded.updated_at
		  where p2p_daily_usage.used_minor + excluded.used_minor <= $4::bigint
		 returning used_minor`,
		sender, dayText, amount.Minor(), capMinor, tx.CreatedAt).Scan(&usedAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		// Nothing was inserted or updated: the cap refused. Returning rolls the
		// posting back with it.
		return "", false, 0, fmt.Errorf("%w: %d + %d would pass %d", ErrDailyCapExceeded,
			mustUsed(ctx, dbTx, sender, dayText), amount.Minor(), capMinor)
	}
	if err != nil {
		return "", false, 0, fmt.Errorf("store: consume p2p cap: %w", err)
	}

	if err := dbTx.Commit(ctx); err != nil {
		return "", false, 0, fmt.Errorf("store: commit: %w", err)
	}
	return tx.ID, false, usedAfter, nil
}

// P2PUsed is how much of the day's allowance a sender has consumed.
func (s *Store) P2PUsed(ctx context.Context, sender int64, day time.Time) (int64, error) {
	return p2pUsedWithin(ctx, s.pool, sender, day.UTC().Format("2006-01-02"))
}

func p2pUsedWithin(ctx context.Context, q querier, sender int64, day string) (int64, error) {
	var used int64
	err := q.QueryRow(ctx,
		`select used_minor from p2p_daily_usage where telegram_id = $1 and day = $2::date`,
		sender, day).Scan(&used)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("store: read p2p usage: %w", err)
	}
	return used, nil
}

// mustUsed reads the usage for an error message; a failure to read is not
// worth masking the real refusal, so it reports 0.
func mustUsed(ctx context.Context, q querier, sender int64, day string) int64 {
	used, err := p2pUsedWithin(ctx, q, sender, day)
	if err != nil {
		return 0
	}
	return used
}

// ── statement ──────────────────────────────────────────────────────────────

// StatementRow is one entry of an account statement.
type StatementRow struct {
	Seq           int64
	TransactionID ledger.TxID
	Reason        string
	Amount        money.Amount
	BalanceAfter  money.Amount
	Counterparty  ledger.AccountID
	At            time.Time
}

// Statement returns the entries of the given accounts, newest first, with seq
// strictly below before (0 means from the newest). It returns at most limit
// rows and, when older ones exist, the cursor for the next page.
func (s *Store) Statement(ctx context.Context, accounts []ledger.AccountID, before int64, limit int) ([]StatementRow, int64, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx,
		`select e.seq, e.transaction_id, t.reason, e.asset, e.minor, e.balance_after, e.created_at,
		        (select case when count(*) = 1 then min(o.account_id) end
		           from entries o
		          where o.transaction_id = e.transaction_id and o.account_id <> e.account_id)
		   from entries e
		   join transactions t on t.id = e.transaction_id
		  where e.account_id = any($1) and ($2::bigint = 0 or e.seq < $2::bigint)
		  order by e.seq desc
		  limit $3`,
		accountStrings(accounts), before, limit+1)
	if err != nil {
		return nil, 0, fmt.Errorf("store: statement: %w", err)
	}
	defer rows.Close()

	var out []StatementRow
	for rows.Next() {
		var (
			r            StatementRow
			asset        money.Asset
			minor, after int64
			counterparty *string
		)
		if err := rows.Scan(&r.Seq, &r.TransactionID, &r.Reason, &asset, &minor, &after, &r.At, &counterparty); err != nil {
			return nil, 0, fmt.Errorf("store: statement: %w", err)
		}
		if r.Amount, err = money.New(asset, minor); err != nil {
			return nil, 0, err
		}
		if r.BalanceAfter, err = money.New(asset, after); err != nil {
			return nil, 0, err
		}
		if counterparty != nil {
			r.Counterparty = ledger.AccountID(*counterparty)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var next int64
	if len(out) > limit {
		out = out[:limit]
		next = out[len(out)-1].Seq
	}
	return out, next, nil
}
