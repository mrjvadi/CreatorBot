package payments

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// The pace of asking a provider.
const (
	fastPace  = 3 * time.Minute
	slowPace  = 15 * time.Minute
	lingering = 2 * time.Hour  // asked slowly after the page ended
	moneyWait = 48 * time.Hour // money arrived but is not settled
	claimFor  = 30 * time.Second
	mostNamed = 5
)

// Why the engine itself holds a payment (catalogue keys).
const (
	HeldCredentials = "pay.held.credentials" //nolint:gosec // a catalogue key
	HeldRepeated    = "pay.held.repeated"
	HeldAmount      = "pay.held.amount"
	HeldPartial     = "pay.held.partial"
	HeldOrder       = "pay.held.order"
	// HeldSilent: the time is over and nothing was ever heard from the gateway.
	HeldSilent = "pay.silent"
)

// Check asks the provider about a payment now, whatever the schedule says: the
// payer's return, a webhook, the button.
func (e *Engine) Check(ctx context.Context, id int64) (Payment, error) {
	return e.check(ctx, id, nil, false)
}

// claim lets one caller at a time ask about a payment; scheduled asks also
// need it to be due.
func (e *Engine) claim(ctx context.Context, id int64, scheduled bool) (bool, error) {
	now := e.now()
	tag, err := e.c.DB.Exec(ctx, `update pay_details set asking_until = $2,
		next_ask_at = case when $4 then $5 else next_ask_at end
		where payment_id = $1 and state not in ('paid', 'refunded') and token <> ''
		and (asking_until is null or asking_until < $3) and (not $4 or next_ask_at <= $3)`,
		id, now.Add(claimFor), now, scheduled, now.Add(fastPace))
	return err == nil && tag.RowsAffected() == 1, err
}

func (e *Engine) release(ctx context.Context, id int64) {
	if _, err := e.c.DB.Exec(context.WithoutCancel(ctx), `update pay_details set asking_until = null where payment_id = $1`, id); err != nil {
		e.c.Log.Warn("payments: release a claim", "payment", id, "err", err)
	}
}

// name keeps ids a return or a webhook brought, newest first.
func (e *Engine) name(ctx context.Context, id int64, named string) error {
	if named == "" || len(named) > 128 {
		return nil
	}
	return e.inTx(ctx, func(tx pgx.Tx) error {
		d, err := e.lockDetail(ctx, tx, id)
		if err != nil {
			return err
		}
		list := append([]string{named}, slices.DeleteFunc(d.Named, func(s string) bool { return s == named })...)
		if len(list) > mostNamed {
			list = list[:mostNamed]
		}
		raw, _ := json.Marshal(list)
		_, err = tx.Exec(ctx, `update pay_details set named = $2 where payment_id = $1`, id, raw)
		return err
	})
}

func (e *Engine) check(ctx context.Context, id int64, named []string, scheduled bool) (Payment, error) {
	for _, n := range named {
		if err := e.name(ctx, id, n); err != nil {
			return Payment{}, err
		}
	}
	ok, err := e.claim(ctx, id, scheduled)
	if err != nil {
		return Payment{}, err
	}
	d, err := e.detail(ctx, id)
	if err == nil && d.Token == "" {
		return d.Payment, ErrState // not a gateway's payment: nothing to ask
	}
	if err != nil || !ok {
		if err == nil && d.State != Paid && d.State != Refunded && !scheduled {
			err = ErrBusy
		}
		return d.Payment, err
	}
	defer e.release(ctx, id)
	m, err := e.methodBy(ctx, e.c.DB, `id = $1`, d.MethodID)
	if err != nil {
		return d.Payment, err
	}
	return e.apply(ctx, id, e.ask(ctx, m, d))
}

// ask gets the provider's word; Unknown when none can be had.
func (e *Engine) ask(ctx context.Context, m Method, d detail) gateway.Verdict {
	g, cfg, err := e.gatewayFor(m)
	if cfg != nil && !e.same(d, m.Kind, cfg) {
		return gateway.Verdict{State: gateway.Held, Reason: HeldCredentials}
	}
	if err != nil {
		e.c.Log.Warn("payments: cannot ask the gateway", "kind", m.Kind, "payment", d.ID)
		return gateway.Verdict{}
	}
	v, err := g.Check(ctx, gateway.Opened{Order: e.order(m, d), Reference: d.ProviderRef, Asked: d.ProviderAsked,
		Kept: d.Kept, Named: d.Named})
	var r *gateway.Refused
	switch {
	case errors.As(err, &r) && r.Setup:
		// the keys or the address are refused: nothing is known about the money
		e.setupProblem(ctx, m, r.Msg)
		return gateway.Verdict{}
	case err != nil:
		e.c.Log.Warn("payments: the gateway did not answer", "kind", m.Kind, "payment", d.ID)
		return gateway.Verdict{}
	case v.State != gateway.Unknown && !v.Unasked:
		e.clearProblem(ctx, m)
	}
	return v
}

func (e *Engine) same(d detail, kind string, cfg gateway.Config) bool {
	cred, _ := e.credentials(kind, cfg)
	return cred == d.CredPrint
}

// apply acts on a provider's word.
func (e *Engine) apply(ctx context.Context, id int64, v gateway.Verdict) (Payment, error) {
	p, changed, err := e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
		return e.verdict(ctx, tx, d, v)
	})
	if errors.Is(err, ErrDuplicate) {
		p, changed, err = e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
			return d.State != Held, e.hold(ctx, tx, d, HeldRepeated)
		})
	}
	if errors.Is(err, ErrDecided) {
		// an older version of the bot decided it: stop asking
		if _, e2 := e.c.DB.Exec(ctx, `update pay_details set next_ask_at = null where payment_id = $1`, id); e2 != nil {
			e.c.Log.Warn("payments: stop asking", "payment", id, "err", e2)
		}
	}
	if changed && p.State != Failed {
		e.after(ctx, p, 0)
	}
	return p, err
}

// verdict moves the locked payment; it says whether anybody is to be told.
func (e *Engine) verdict(ctx context.Context, tx pgx.Tx, d *detail, v gateway.Verdict) (bool, error) {
	if d.State == Paid || d.State == Refunded {
		return false, nil
	}
	m, err := e.methodBy(ctx, tx, `id = $1`, d.MethodID)
	if err != nil {
		return false, err
	}
	d.MoneyIn = d.MoneyIn || v.MoneyIn
	if _, err := tx.Exec(ctx, `update pay_details set asks = asks + 1, money_in = $2 where payment_id = $1`, d.ID, d.MoneyIn); err != nil {
		return false, err
	}
	switch v.State {
	case gateway.Paid:
		return true, e.paidByProvider(ctx, tx, d, v)
	case gateway.Held:
		if d.State == Held {
			return false, e.stopAsking(ctx, tx, d.ID)
		}
		return true, e.hold(ctx, tx, d, v.Reason)
	case gateway.Closed:
		if d.State == Open {
			return true, e.closeTx(ctx, tx, d, 0)
		}
		return false, e.stopAsking(ctx, tx, d.ID)
	}
	return e.schedule(ctx, tx, d, m.Kind, v)
}

// paidByProvider settles, unless that provider transaction paid another
// payment already.
func (e *Engine) paidByProvider(ctx context.Context, tx pgx.Tx, d *detail, v gateway.Verdict) error {
	ref := v.Reference
	if ref == "" {
		ref = d.ProviderRef
	}
	if ref != "" {
		var used bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from pay_details where kind = $1 and paid_ref = $2 and payment_id <> $3)`,
			d.Kind, ref, d.ID).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrDuplicate
		}
	}
	d.PaidRef = ref
	return e.confirm(ctx, tx, d, 0, "gateway")
}

// schedule sets the next ask, or ends the payment when its time is over.
func (e *Engine) schedule(ctx context.Context, tx pgx.Tx, d *detail, kind string, v gateway.Verdict) (bool, error) {
	if d.State != Open {
		return false, e.followUp(ctx, tx, *d)
	}
	var info gateway.Info // zero for a kind this version no longer has
	if d, ok := e.drivers[kind]; ok {
		info = d.Info()
	}
	now := e.now()
	fast := d.PageExpires.Add(info.MoneyBack)
	until := d.PageExpires.Add(max(info.MoneyBack, lingering))
	if d.MoneyIn {
		if t := d.CreatedAt.Add(moneyWait); t.After(until) {
			until = t
		}
	}
	if !now.Before(until) {
		switch {
		case d.MoneyIn:
			return true, e.hold(ctx, tx, d, HeldPartial)
		case info.WebhookOnly || v.Unasked || v.State == gateway.Unknown:
			// nobody ever said it was not paid
			return true, e.hold(ctx, tx, d, HeldSilent)
		}
		return true, e.closeTx(ctx, tx, d, 0)
	}
	pace := slowPace
	if now.Before(fast) {
		pace = fastPace
	}
	_, err := tx.Exec(ctx, `update pay_details set next_ask_at = $2, ask_until = $3, updated_at = $4 where payment_id = $1`,
		d.ID, now.Add(pace), until, now)
	return false, err
}

func (e *Engine) stopAsking(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `update pay_details set next_ask_at = null where payment_id = $1`, id)
	return err
}

// followUp keeps asking about a closed or held payment a late call named,
// until its time ends; its state stays as it is.
func (e *Engine) followUp(ctx context.Context, tx pgx.Tx, d detail) error {
	now := e.now()
	if !now.Before(d.AskUntil) {
		return e.stopAsking(ctx, tx, d.ID)
	}
	_, err := tx.Exec(ctx, `update pay_details set next_ask_at = $2 where payment_id = $1`, d.ID, now.Add(fastPace))
	return err
}

// setupProblem records a refused setup and tells the owner the first time.
func (e *Engine) setupProblem(ctx context.Context, m Method, message string) {
	if r := []rune(message); len(r) > 300 {
		message = string(r[:300])
	}
	if message == "" {
		message = "setup"
	}
	tag, err := e.c.DB.Exec(ctx, `update pay_methods set problem = $2 where id = $1 and problem = ''`, m.ID, message)
	if err != nil {
		e.c.Log.Warn("payments: note a setup problem", "kind", m.Kind, "err", err)
		return
	}
	if tag.RowsAffected() == 1 && e.c.Events != nil {
		e.c.Events.GatewaySetup(ctx, m.Kind, message)
	}
}

func (e *Engine) clearProblem(ctx context.Context, m Method) {
	if m.Problem == "" {
		return
	}
	if _, err := e.c.DB.Exec(ctx, `update pay_methods set problem = '' where id = $1`, m.ID); err != nil {
		e.c.Log.Warn("payments: clear a setup problem", "kind", m.Kind, "err", err)
	}
}
