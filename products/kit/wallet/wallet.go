// Package wallet is a customer's account balance with an append-only ledger,
// shared by the products that sell for money (the VPN bot now; the uploader's
// own copy in internal/store/wallet.go is the same design and moves here).
//
// One balance per (user, currency) in the currency's minor unit, never below
// zero. Every change writes one ledger row in the same transaction, so a
// user's ledger always sums to their balance. A debit is a conditional UPDATE
// ("balance + delta >= 0"), not a read and a write: two purchases at once
// serialise on the row and the second sees the first's result.
//
// The product owns the tables (RLS, grants, the currency and reason CHECKs);
// this package only fixes their shape, see Schema. instance_id is filled by
// the column default, so nothing here names it.
package wallet

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Schema is the shape a product's migration must give its tables (columns
// beyond these are allowed; instance_id defaults to the product's identity).
//
//	wallet_balances (instance_id, telegram_id bigint, currency text, balance bigint check (>= 0),
//	                 updated_at timestamptz default now(), primary key (instance_id, telegram_id, currency))
//	wallet_ledger   (instance_id, id bigint identity, telegram_id, currency, delta bigint check (<> 0),
//	                 balance_after bigint check (>= 0), reason text, payment_id bigint null, ref text,
//	                 actor bigint null, note text, created_at timestamptz default now())
//	unique index on wallet_ledger (instance_id, payment_id, reason) where payment_id is not null
//
// The app role gets select, insert and update on balances and only select and
// insert on the ledger: it can neither rewrite nor erase history.
const Schema = "wallet_balances, wallet_ledger"

// Reasons every product's ledger understands. A product may add its own.
const (
	ReasonTopup       = "topup"
	ReasonPurchase    = "purchase"
	ReasonRefund      = "refund"
	ReasonAdminAdjust = "admin_adjust"
)

var (
	// ErrInsufficient is a debit the balance cannot cover.
	ErrInsufficient = errors.New("wallet: the balance is too low")
	// ErrInvalid is a move without an amount, currency or reason.
	ErrInvalid = errors.New("wallet: invalid move")
)

// Move is one change of a balance.
type Move struct {
	User      int64
	Currency  string
	Delta     int64 // credit > 0, debit < 0
	Reason    string
	PaymentID int64 // 0 = none; (PaymentID, Reason) is unique, so a retry cannot credit twice
	Ref       string
	Actor     int64 // the admin behind an adjustment or refund; 0 = the user's own action
	Note      string
}

// Apply changes the balance and writes the ledger row inside tx. It returns
// the ledger id and the balance after. A debit the balance cannot cover is
// ErrInsufficient; a second move with the same (PaymentID, Reason) is
// pgstore.ErrConflict, which the caller treats as "already done".
func Apply(ctx context.Context, tx pgx.Tx, m Move) (ledgerID, after int64, err error) {
	if m.Delta == 0 || m.Currency == "" || m.Reason == "" || m.User == 0 {
		return 0, 0, fmt.Errorf("%w: a move needs a user, an amount, a currency and a reason", ErrInvalid)
	}
	if m.Delta > 0 {
		err = tx.QueryRow(ctx, `
			insert into wallet_balances (telegram_id, currency, balance) values ($1, $2, $3)
			on conflict (instance_id, telegram_id, currency)
			do update set balance = wallet_balances.balance + $3, updated_at = now()
			returning balance`, m.User, m.Currency, m.Delta).Scan(&after)
	} else {
		err = tx.QueryRow(ctx, `
			update wallet_balances set balance = balance + $3, updated_at = now()
			 where telegram_id = $1 and currency = $2 and balance + $3 >= 0
			returning balance`, m.User, m.Currency, m.Delta).Scan(&after)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, ErrInsufficient
		}
	}
	if err != nil {
		return 0, 0, pgstore.Wrap("wallet balance", err)
	}
	err = tx.QueryRow(ctx, `
		insert into wallet_ledger (telegram_id, currency, delta, balance_after, reason, payment_id, ref, actor, note)
		values ($1, $2, $3, $4, $5, nullif($6::bigint, 0), $7, nullif($8::bigint, 0), $9) returning id`,
		m.User, m.Currency, m.Delta, after, m.Reason, m.PaymentID, m.Ref, m.Actor, m.Note).Scan(&ledgerID)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return 0, 0, fmt.Errorf("wallet ledger: %w", pgstore.ErrConflict)
		}
		return 0, 0, pgstore.Wrap("wallet ledger", err)
	}
	return ledgerID, after, nil
}

// Querier is a pool or a transaction.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Balance is the user's balance in one currency (0 when they have none).
func Balance(ctx context.Context, q Querier, user int64, currency string) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `select coalesce(sum(balance), 0) from wallet_balances where telegram_id = $1 and currency = $2`,
		user, currency).Scan(&n)
	return n, pgstore.Wrap("wallet balance", err)
}

// Balances lists every non-zero balance of a user.
func Balances(ctx context.Context, q Querier, user int64) (map[string]int64, error) {
	rows, err := q.Query(ctx, `select currency, balance from wallet_balances where telegram_id = $1 and balance > 0`, user)
	if err != nil {
		return nil, pgstore.Wrap("wallet balances", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var c string
		var n int64
		if err := rows.Scan(&c, &n); err != nil {
			return nil, pgstore.Wrap("wallet balances", err)
		}
		out[c] = n
	}
	return out, pgstore.Wrap("wallet balances", rows.Err())
}

// Row is one ledger entry.
type Row struct {
	ID           int64
	User         int64
	Currency     string
	Delta        int64
	BalanceAfter int64
	Reason       string
	PaymentID    int64
	Ref          string
	Actor        int64
	Note         string
	At           time.Time
}

// Ledger lists a user's rows newest first. before is a keyset cursor (ids
// below it; 0 = from the newest); currency "" means every currency.
func Ledger(ctx context.Context, q Querier, user int64, currency string, before int64, limit int) ([]Row, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := q.Query(ctx, `
		select id, telegram_id, currency, delta, balance_after, reason, coalesce(payment_id, 0), ref, coalesce(actor, 0), note, created_at
		  from wallet_ledger
		 where telegram_id = $1 and ($2 = '' or currency = $2) and ($3::bigint = 0 or id < $3)
		 order by id desc limit $4`, user, currency, before, limit)
	if err != nil {
		return nil, pgstore.Wrap("wallet ledger", err)
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.ID, &r.User, &r.Currency, &r.Delta, &r.BalanceAfter, &r.Reason, &r.PaymentID, &r.Ref, &r.Actor, &r.Note, &r.At); err != nil {
			return nil, pgstore.Wrap("wallet ledger", err)
		}
		out = append(out, r)
	}
	return out, pgstore.Wrap("wallet ledger", rows.Err())
}

// Totals is the balance and the sum of the ledger's deltas: the two numbers
// that must be equal.
func Totals(ctx context.Context, q Querier, user int64, currency string) (balance, ledgerSum int64, err error) {
	err = q.QueryRow(ctx, `
		select coalesce((select sum(balance) from wallet_balances where telegram_id = $1 and currency = $2), 0),
		       coalesce((select sum(delta) from wallet_ledger where telegram_id = $1 and currency = $2), 0)`,
		user, currency).Scan(&balance, &ledgerSum)
	return balance, ledgerSum, pgstore.Wrap("wallet totals", err)
}
