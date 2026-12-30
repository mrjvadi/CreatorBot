package payments

import (
	"context"
	"crypto/subtle"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/bankfeed"
)

// What came of a deposit.
const (
	DepositMatched   = "matched"
	DepositUnmatched = "unmatched"
	DepositAmbiguous = "ambiguous"
	DepositIgnored   = "ignored"
)

// Why a deposit paid nothing (catalogue keys).
const (
	NoteUnrecognised = "pay.dep.unrecognised"
	NoteOld          = "pay.dep.old"
	NoteOff          = "pay.dep.off"
	NoteNone         = "pay.dep.none"
	NoteSeveral      = "pay.dep.several"
	NoteBlocked      = "pay.dep.blocked"
	NoteDecided      = "pay.dep.decided"
)

const (
	listensBack = 72 * time.Hour
	clockSkew   = 10 * time.Minute
)

// Deposit is one bank SMS and what came of it.
type Deposit struct {
	ID         int64
	Source     string
	ExternalID string
	AmountRial int64 // 0: none read
	Bank       string
	Sender     string
	Body       string
	ReceivedAt time.Time
	Status     string
	Note       string
	PaymentID  int64
}

const depositCols = `id, source, external_id, coalesce(amount_rial, 0), bank, sender, body, received_at, status, note, coalesce(payment_id, 0)`

func scanDeposit(r pgx.Row) (Deposit, error) {
	var d Deposit
	err := r.Scan(&d.ID, &d.Source, &d.ExternalID, &d.AmountRial, &d.Bank, &d.Sender, &d.Body, &d.ReceivedAt, &d.Status, &d.Note, &d.PaymentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// DepositKey checks the key a source sent for the card method with public id
// public. Anything wrong is ErrNotFound: a stranger learns nothing.
func (e *Engine) DepositKey(ctx context.Context, public, source, key string) (Method, error) {
	m, err := e.methodBy(ctx, e.c.DB, `kind = $1 and public_id = $2`, KindCard, public)
	if err != nil {
		return Method{}, err
	}
	secrets, err := e.open(m)
	if err != nil {
		return Method{}, err
	}
	field := FieldForAppKey
	if source == bankfeed.Rikhtam {
		field = FieldRikhtamKey
	}
	want := secrets[field]
	if want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(key)) != 1 {
		return Method{}, ErrNotFound
	}
	return m, nil
}

// TakeDeposit keeps one SMS, once by its source's id, and approves the one open
// card payment of its sum. Money never goes to a payment on a guess.
func (e *Engine) TakeDeposit(ctx context.Context, m Method, in bankfeed.Deposit) (Deposit, error) {
	var out Deposit
	var paid *detail
	var isNew bool
	err := e.inTx(ctx, func(tx pgx.Tx) error {
		out, paid, isNew = Deposit{}, nil, false
		// one deposit, and one unique sum, at a time
		if _, err := e.methodBy(ctx, tx, `id = $1 for update`, m.ID); err != nil {
			return err
		}
		var id int64
		err := tx.QueryRow(ctx, `insert into pay_deposits (source, external_id, amount_rial, bank, sender, body, received_at, status, created_at)
			values ($1,$2,nullif($3::bigint,0),$4,$5,$6,$7,'unmatched',$8) on conflict (instance_id, source, external_id) do nothing returning id`,
			in.Source, in.ExternalID, in.AmountRial, in.Bank, in.Sender, in.Body, in.ReceivedAt, e.now()).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			out, err = scanDeposit(tx.QueryRow(ctx, `select `+depositCols+` from pay_deposits where source = $1 and external_id = $2`,
				in.Source, in.ExternalID))
			return err
		}
		if err != nil {
			return err
		}
		isNew = true
		if paid, err = e.decideDeposit(ctx, tx, m, in, id); err != nil {
			return err
		}
		out, err = scanDeposit(tx.QueryRow(ctx, `select `+depositCols+` from pay_deposits where id = $1`, id))
		return err
	})
	if err != nil {
		return Deposit{}, err
	}
	switch {
	case paid != nil:
		e.after(ctx, paid.Payment, 0)
	case isNew && (out.Status == DepositUnmatched || out.Status == DepositAmbiguous || lateMoney(out)) && e.c.Events != nil:
		e.c.Events.Unmatched(ctx, out)
	}
	return out, nil
}

// lateMoney is an SMS with a sum that came too late to be matched: the owner
// is told, so the money is not forgotten.
func lateMoney(d Deposit) bool { return d.Note == NoteOld && d.AmountRial > 0 }

// decideDeposit matches a new deposit, writes what came of it and returns the
// payment it paid, if any.
func (e *Engine) decideDeposit(ctx context.Context, tx pgx.Tx, m Method, in bankfeed.Deposit, id int64) (*detail, error) {
	status, note, d, err := e.match(ctx, tx, m, in)
	if err != nil {
		return nil, err
	}
	var payment int64
	var paid *detail
	if d != nil {
		switch err := e.confirm(ctx, tx, d, 0, "sms"); {
		case errors.Is(err, ErrDecided):
			status, note = DepositUnmatched, NoteDecided
		case err != nil:
			return nil, err
		default:
			status, note, payment, paid = DepositMatched, "", d.ID, d
		}
	}
	_, err = tx.Exec(ctx, `update pay_deposits set status = $2, note = $3, payment_id = nullif($4::bigint,0) where id = $1`,
		id, status, note, payment)
	return paid, err
}

// screen says why a deposit is not even looked at; "" if it is.
func (e *Engine) screen(ctx context.Context, m Method, in bankfeed.Deposit) string {
	now := e.now()
	if !in.Arrived.IsZero() {
		now = in.Arrived
	}
	switch {
	case !in.Recognised || in.AmountRial <= 0 || in.AmountRial%10 != 0:
		return NoteUnrecognised
	case in.ReceivedAt.Before(now.Add(-listensBack)) || in.ReceivedAt.After(now.Add(clockSkew)):
		return NoteOld
	case !e.smsOn(ctx, m) || !m.Enabled:
		return NoteOff
	}
	return ""
}

// match finds the one payment a deposit pays, locked; nil with the reason
// otherwise.
func (e *Engine) match(ctx context.Context, tx pgx.Tx, m Method, in bankfeed.Deposit) (string, string, *detail, error) {
	if why := e.screen(ctx, m, in); why != "" {
		return DepositIgnored, why, nil, nil
	}
	// only a payment that asked a sum of its own (asked > price) can be told
	// apart from any other
	rows, err := tx.Query(ctx, `select payment_id from pay_details where kind = $1 and method_id = $2 and asked_minor = $3
		and asked_minor > price_minor and currency = 'IRT' and state in ('open', 'review')
		and created_at <= $4 and created_at >= $5 limit 3`,
		KindCard, m.ID, in.AmountRial/10, in.ReceivedAt.Add(clockSkew), in.ReceivedAt.Add(-listensBack))
	if err != nil {
		return "", "", nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return "", "", nil, err
	}
	if len(ids) > 1 {
		return DepositAmbiguous, NoteSeveral, nil, nil
	}
	if len(ids) == 0 {
		return DepositUnmatched, NoteNone, nil, nil
	}
	d, err := e.lockDetail(ctx, tx, ids[0])
	if err != nil {
		return "", "", nil, err
	}
	if d.State != Open && d.State != Review {
		return DepositUnmatched, NoteNone, nil, nil
	}
	ok, err := allowed(ctx, tx, m.ID, d.User)
	if err != nil {
		return "", "", nil, err
	}
	if !ok {
		return DepositUnmatched, NoteBlocked, nil, nil
	}
	return DepositMatched, "", &d, nil
}

// Attach is the owner saying which card payment a deposit paid. The deposit
// must cover the price; a deposit pays one payment only.
func (e *Engine) Attach(ctx context.Context, deposit, payment, by int64) (Payment, error) {
	var p Payment
	err := e.inTx(ctx, func(tx pgx.Tx) error {
		dep, err := scanDeposit(tx.QueryRow(ctx, `select `+depositCols+` from pay_deposits where id = $1 for update`, deposit))
		if err != nil {
			return err
		}
		if dep.Status == DepositMatched {
			return ErrState
		}
		d, err := e.lockDetail(ctx, tx, payment)
		if err != nil {
			return err
		}
		if d.Kind != KindCard || d.Currency != "IRT" || !slices.Contains([]State{Open, Review, Held, Failed}, d.State) {
			return ErrState
		}
		if dep.AmountRial < d.Price*10 {
			return invalid("the deposit is smaller than the price")
		}
		if err := e.confirm(ctx, tx, &d, by, "deposit "+strconv.FormatInt(deposit, 10)); err != nil {
			return err
		}
		p = d.Payment
		_, err = tx.Exec(ctx, `update pay_deposits set status = 'matched', note = '', payment_id = $2 where id = $1`, deposit, payment)
		return err
	})
	if err == nil {
		e.after(ctx, p, by)
	}
	return p, err
}

// Deposits lists the kept SMS newest first; never nil. status "" is all.
func (e *Engine) Deposits(ctx context.Context, status string, before int64) ([]Deposit, error) {
	rows, err := e.c.DB.Query(ctx, `select `+depositCols+` from pay_deposits where ($1 = '' or status = $1)
		and ($2::bigint = 0 or id < $2) order by id desc limit 50`, status, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Deposit{}
	for rows.Next() {
		d, err := scanDeposit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
