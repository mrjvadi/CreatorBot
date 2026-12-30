package payments

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// detail is one pay_details row.
type detail struct {
	Payment
	MethodID      int64
	Token         string
	ProviderOrder string
	ProviderRef   string
	PaidRef       string
	PageURL       string
	PageExpires   time.Time
	ProviderAsked int64
	Kept          map[string]string
	Named         []string
	NextAsk       time.Time
	AskUntil      time.Time
	Asks          int
	CredPrint     string
	AutoAt        time.Time
}

const detailCols = `payment_id, order_ref, user_id, kind, method_id, card_id, price_minor, currency, asked_minor, asked_currency,
	title, state, reference, receipt_file_id, receipt_kind, lapsed, late, token, provider_order, provider_ref, paid_ref, page_url,
	page_expires, provider_asked, kept, named, held_reason, money_in, next_ask_at, ask_until, asks, test_mode, cred_print, auto_at,
	decided_by, decided_at, created_at`

func orZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// nullTime stores a zero time as null.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (e *Engine) scanDetail(r pgx.Row) (detail, error) {
	var d detail
	var method, card *int64
	var pageExp, next, until, auto, decided *time.Time
	var kept, named []byte
	var state string
	err := r.Scan(&d.ID, &d.Order, &d.User, &d.Kind, &method, &card, &d.Price, &d.Currency, &d.Asked, &d.AskedCurrency,
		&d.Title, &state, &d.Reference, &d.ReceiptFile, &d.ReceiptKind, &d.Lapsed, &d.Late, &d.Token, &d.ProviderOrder,
		&d.ProviderRef, &d.PaidRef, &d.PageURL, &pageExp, &d.ProviderAsked, &kept, &named, &d.HeldReason, &d.MoneyIn, &next,
		&until, &d.Asks, &d.Test, &d.CredPrint, &auto, &d.DecidedBy, &decided, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.State = State(state)
	if method != nil {
		d.MethodID = *method
	}
	if card != nil {
		d.CardID = *card
	}
	d.PageExpires, d.NextAsk, d.AskUntil, d.AutoAt, d.DecidedAt = orZero(pageExp), orZero(next), orZero(until), orZero(auto), orZero(decided)
	if err := json.Unmarshal(kept, &d.Kept); err != nil {
		return d, err
	}
	if err := json.Unmarshal(named, &d.Named); err != nil {
		return d, err
	}
	d.Code = e.c.Codes.Code(d.ID)
	return d, nil
}

func (e *Engine) lockDetail(ctx context.Context, tx pgx.Tx, id int64) (detail, error) {
	return e.scanDetail(tx.QueryRow(ctx, `select `+detailCols+` from pay_details where payment_id = $1 for update`, id))
}

func (e *Engine) detail(ctx context.Context, id int64) (detail, error) {
	return e.scanDetail(e.c.DB.QueryRow(ctx, `select `+detailCols+` from pay_details where payment_id = $1`, id))
}

func (e *Engine) insertDetail(ctx context.Context, tx pgx.Tx, d detail) error {
	_, err := tx.Exec(ctx, `insert into pay_details (payment_id, order_ref, user_id, kind, method_id, card_id, price_minor,
		currency, asked_minor, asked_currency, title, state, token, provider_order, test_mode, cred_print, late,
		decided_at, created_at, updated_at)
		values ($1,$2,$3,$4,nullif($5::bigint,0),nullif($6::bigint,0),$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$19)`,
		d.ID, d.Order, d.User, d.Kind, d.MethodID, d.CardID, d.Price, d.Currency, d.Asked, d.AskedCurrency, d.Title,
		string(d.State), d.Token, d.ProviderOrder, d.Test, d.CredPrint, d.Late, nullTime(d.DecidedAt), d.CreatedAt)
	return err
}

// saveDecision writes the fields a decision changes.
func (e *Engine) saveDecision(ctx context.Context, tx pgx.Tx, d detail) error {
	_, err := tx.Exec(ctx, `update pay_details set state = $2, reference = $3, receipt_file_id = $4, receipt_kind = $5,
		lapsed = $6, late = $7, paid_ref = $8, held_reason = $9, money_in = $10, decided_by = $11, decided_at = $12,
		next_ask_at = $13, auto_at = $14, updated_at = $15 where payment_id = $1`,
		d.ID, string(d.State), d.Reference, d.ReceiptFile, d.ReceiptKind, d.Lapsed, d.Late, d.PaidRef, d.HeldReason, d.MoneyIn,
		d.DecidedBy, nullTime(d.DecidedAt), nullTime(d.NextAsk), nullTime(d.AutoAt), e.now())
	return err
}

// Payment reads one payment.
func (e *Engine) Payment(ctx context.Context, id int64) (Payment, error) {
	d, err := e.detail(ctx, id)
	return d.Payment, err
}

// Filter narrows Payments; zero values mean any.
type Filter struct {
	States []State
	Kind   string
	User   int64
	Code   string // a tracking code; one that is no payment's finds nothing
	Before int64  // keyset: ids below this
	Limit  int
}

// Payments lists newest first; never nil.
func (e *Engine) Payments(ctx context.Context, f Filter) ([]Payment, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	var only int64
	if f.Code != "" {
		id, ok := e.c.Codes.Row(f.Code)
		if !ok {
			return []Payment{}, nil
		}
		only = id
	}
	states := make([]string, 0, len(f.States))
	for _, s := range f.States {
		states = append(states, string(s))
	}
	rows, err := e.c.DB.Query(ctx, `select `+detailCols+` from pay_details
		where (cardinality($1::text[]) = 0 or state = any($1)) and ($2 = '' or kind = $2) and ($3::bigint = 0 or user_id = $3)
		and ($4::bigint = 0 or payment_id < $4) and ($5::bigint = 0 or payment_id = $5)
		order by payment_id desc limit $6`, states, f.Kind, f.User, f.Before, only, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Payment{}
	for rows.Next() {
		d, err := e.scanDetail(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d.Payment)
	}
	return out, rows.Err()
}
