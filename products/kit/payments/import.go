package payments

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Imported is a payment a bot made before it had the engine.
type Imported struct {
	// Payment as the product's row says it is now. Code is ignored.
	Payment Payment
	// ProviderRef is the gateway's reference of a page that may still be paid.
	ProviderRef string
	// PageUntil is until when that page takes money. One that has passed is
	// not asked about by itself, only when the payer or a return asks.
	PageUntil time.Time
}

// Import gives each earlier payment its engine row, so it can be approved,
// asked about, refunded and listed. It may run at every start: a row that
// exists follows the product only where the product's row moved on (an older
// version of the bot decided it, or took its receipt, after a rollback).
// Methods must be adopted first. It returns how many rows could not be taken.
func (e *Engine) Import(ctx context.Context, list []Imported) (skipped int, err error) {
	methods, err := e.Methods(ctx)
	if err != nil {
		return 0, err
	}
	byKind := map[string]Method{}
	for _, m := range methods {
		byKind[m.Kind] = m
	}
	for _, in := range list {
		err := e.inTx(ctx, func(tx pgx.Tx) error { return e.importOne(ctx, tx, byKind[in.Payment.Kind], in) })
		switch {
		case err == nil:
		case unique(err) || check(err):
			skipped++
			e.c.Log.Warn("payments: an earlier payment was not taken over", "payment", in.Payment.ID, "kind", in.Payment.Kind)
		default:
			return skipped, err
		}
	}
	return skipped, nil
}

func (e *Engine) importOne(ctx context.Context, tx pgx.Tx, m Method, in Imported) error {
	p := in.Payment
	var done *time.Time
	if p.State == Paid || p.State == Refunded {
		done = nullTime(e.now()) // the old version delivered it
	}
	tok, cred, test := "", "", false
	var nextAsk, askUntil, pageUntil *time.Time
	// a page an earlier version gave up on may still be paid: it is asked about too
	live := p.State == Open || p.State == Failed && in.PageUntil.After(e.now())
	if in.ProviderRef != "" && live && e.drivers[p.Kind] != nil && m.ID != 0 {
		cfg, err := e.config(m)
		if err != nil {
			return err
		}
		tok = token()
		cred, test = e.credentials(p.Kind, cfg)
		pageUntil = nullTime(in.PageUntil)
		askUntil = nullTime(in.PageUntil.Add(lingering))
		if in.PageUntil.After(e.now()) {
			nextAsk = nullTime(e.now())
		}
	}
	_, err := tx.Exec(ctx, `insert into pay_details as d (payment_id, order_ref, user_id, kind, method_id, price_minor, currency,
			asked_minor, asked_currency, title, state, reference, receipt_file_id, receipt_kind, lapsed, decided_by,
			decided_at, created_at, updated_at, done_at, token, provider_ref, provider_asked, page_expires, next_ask_at,
			ask_until, cred_print, test_mode)
		values ($1,$2,$3,$4,nullif($5::bigint,0),$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28)
		on conflict (instance_id, payment_id) do update set state = excluded.state, reference = excluded.reference,
			receipt_file_id = excluded.receipt_file_id, receipt_kind = excluded.receipt_kind, decided_by = excluded.decided_by,
			decided_at = excluded.decided_at, done_at = excluded.done_at, auto_at = null,
			-- given up on by an earlier version: an ask still owed is made
			next_ask_at = case when excluded.state = 'failed' then d.next_ask_at end,
			updated_at = excluded.updated_at
		where (excluded.state in ('paid', 'rejected', 'refunded') and d.state <> excluded.state)
			or (d.state = 'open' and excluded.state in ('review', 'failed'))`,
		p.ID, p.Order, p.User, p.Kind, m.ID, p.Price, p.Currency, p.Asked, p.AskedCurrency, cut(p.Title, 200), string(p.State),
		p.Reference, p.ReceiptFile, p.ReceiptKind, p.Lapsed, p.DecidedBy, nullTime(p.DecidedAt), p.CreatedAt, e.now(), done,
		tok, in.ProviderRef, p.Asked, pageUntil, nextAsk, askUntil, cred, test)
	return err
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// check is a row the database's rules refuse.
func check(err error) bool { return pgCode(err, "23514") }
