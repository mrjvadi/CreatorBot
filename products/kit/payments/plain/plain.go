// Package plain is the orders of a bot that has none of its own: something to
// pay for with a title and a price, or a top-up of the wallet. It implements
// payments.Orders over the tables of its schema.
package plain

import (
	"context"
	_ "embed" // schema.sql is the one copy of the DDL
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/wallet"
)

//go:embed schema.sql
var schemaSQL string

// SchemaSQL is the DDL with the product's own names filled in; it goes after
// payments.SchemaSQL.
func SchemaSQL(currentInstanceFn, appRole string) string {
	return strings.NewReplacer("CURRENT_INSTANCE", currentInstanceFn, "APP_ROLE", appRole).Replace(schemaSQL)
}

// The states of an order.
const (
	Pending   = "pending"
	PaidOrder = "paid"
	Cancelled = "cancelled"
)

// Order is something to pay for. Its reference for the engine is Ref.
type Order struct {
	ID       int64
	User     int64
	Title    string
	Amount   int64
	Currency string
	Topup    bool
	Status   string
}

// Ref is the order's reference for payments.Engine.
func (o Order) Ref() string { return strconv.FormatInt(o.ID, 10) }

// Store implements payments.Orders.
type Store struct {
	DB *pgxpool.Pool
	// Delivered runs when an order was paid, at least once; it must be
	// idempotent. nil: nothing to deliver.
	Delivered func(ctx context.Context, o Order, p payments.Payment)
}

// Create makes a pending order.
func (s *Store) Create(ctx context.Context, user int64, title string, amount int64, currency string, topup bool) (Order, error) {
	o := Order{User: user, Title: title, Amount: amount, Currency: currency, Topup: topup, Status: Pending}
	err := s.DB.QueryRow(ctx, `insert into pay_orders (user_id, title, amount, currency, topup) values ($1,$2,$3,$4,$5) returning id`,
		user, title, amount, currency, topup).Scan(&o.ID)
	return o, err
}

const orderCols = `id, user_id, title, amount, currency, topup, status`

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func get(ctx context.Context, q queryRower, ref, tail string) (Order, error) {
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil {
		return Order{}, payments.ErrNotFound
	}
	var o Order
	err = q.QueryRow(ctx, `select `+orderCols+` from pay_orders where id = $1`+tail, id).
		Scan(&o.ID, &o.User, &o.Title, &o.Amount, &o.Currency, &o.Topup, &o.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, payments.ErrNotFound
	}
	return o, err
}

// Order reads one order.
func (s *Store) Order(ctx context.Context, ref string) (Order, error) { return get(ctx, s.DB, ref, "") }

// Cancel closes a pending order; money that arrives later goes to the wallet.
func (s *Store) Cancel(ctx context.Context, ref string) error {
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil {
		return payments.ErrNotFound
	}
	_, err = s.DB.Exec(ctx, `update pay_orders set status = 'cancelled' where id = $1 and status = 'pending'`, id)
	return err
}

// Payable implements payments.Orders.
func (s *Store) Payable(ctx context.Context, tx pgx.Tx, ref string, user int64) (payments.Due, error) {
	o, err := get(ctx, tx, ref, " for update")
	if err != nil {
		return payments.Due{}, err
	}
	if o.User != user || o.Status != Pending {
		return payments.Due{}, payments.ErrClosed
	}
	return payments.Due{Amount: o.Amount, Currency: o.Currency, Title: o.Title, Topup: o.Topup}, nil
}

func status(s payments.State) string {
	switch s {
	case payments.Paid:
		return "approved"
	case payments.Rejected:
		return "rejected"
	case payments.Failed:
		return "failed"
	case payments.Refunded:
		return "refunded"
	}
	return "pending"
}

// Record implements payments.Orders.
func (s *Store) Record(ctx context.Context, tx pgx.Tx, p payments.Payment, was payments.State) (int64, error) {
	if was == "" {
		order, err := strconv.ParseInt(p.Order, 10, 64)
		if err != nil {
			return 0, payments.ErrNotFound
		}
		var id int64
		err = tx.QueryRow(ctx, `insert into pay_payments (order_id, method, status, amount_minor, currency)
			values ($1,$2,$3,$4,$5) returning id`, order, p.Kind, status(p.State), p.Price, p.Currency).Scan(&id)
		return id, err
	}
	tag, err := tx.Exec(ctx, `update pay_payments set status = $2, reference = $3, receipt_file_id = $4, receipt_kind = $5,
		decided_by = $6 where id = $1 and status = $7`, p.ID, status(p.State), p.Reference, p.ReceiptFile, p.ReceiptKind,
		p.DecidedBy, status(was))
	if err == nil && tag.RowsAffected() == 0 {
		err = payments.ErrDecided
	}
	return p.ID, err
}

// Settle implements payments.Orders: a pending order becomes paid; a top-up,
// and money for an order that closed, goes to the wallet.
func (s *Store) Settle(ctx context.Context, tx pgx.Tx, p payments.Payment) (bool, error) {
	o, err := get(ctx, tx, p.Order, " for update")
	if err != nil {
		return false, err
	}
	late := o.Status != Pending
	if !late {
		if _, err := tx.Exec(ctx, `update pay_orders set status = 'paid' where id = $1`, o.ID); err != nil {
			return false, err
		}
	}
	if (late || o.Topup) && p.Price > 0 {
		if _, _, err := wallet.Apply(ctx, tx, wallet.Move{User: p.User, Currency: p.Currency, Delta: p.Price,
			Reason: wallet.ReasonTopup, PaymentID: p.ID, Ref: "order:" + p.Order}); err != nil {
			return false, err
		}
	}
	return late, nil
}

// Paid implements payments.Orders.
func (s *Store) Paid(ctx context.Context, p payments.Payment) {
	if s.Delivered == nil {
		return
	}
	if o, err := s.Order(ctx, p.Order); err == nil {
		s.Delivered(ctx, o, p)
	}
}
