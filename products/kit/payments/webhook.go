package payments

import (
	"context"
	"errors"
	"net/http"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// Return is the payer coming back from a page: it only makes us ask.
func (e *Engine) Return(ctx context.Context, tok string, r *http.Request) (Payment, error) {
	if tok == "" || len(tok) > 64 {
		return Payment{}, ErrNotFound
	}
	d, err := e.scanDetail(e.c.DB.QueryRow(ctx, `select `+detailCols+` from pay_details where token = $1`, tok))
	if err != nil {
		return Payment{}, err
	}
	return e.ReturnByID(ctx, d.ID, r)
}

// ReturnByID is Return for an older route that names the payment.
func (e *Engine) ReturnByID(ctx context.Context, id int64, r *http.Request) (Payment, error) {
	d, err := e.detail(ctx, id)
	if err != nil {
		return Payment{}, err
	}
	if d.Token == "" {
		return d.Payment, nil
	}
	var named []string
	if m, err := e.methodBy(ctx, e.c.DB, `id = $1`, d.MethodID); err == nil {
		if g, _, err := e.gatewayFor(m); err == nil {
			if n, ok := g.(gateway.Returns); ok && r != nil {
				named = []string{n.Named(r)}
			}
		}
	}
	if err := e.expect(ctx, id); err != nil {
		return Payment{}, err
	}
	p, err := e.check(ctx, id, named, false)
	if errors.Is(err, ErrBusy) || errors.Is(err, ErrDecided) {
		err = nil // the named id is kept and the schedule asks
	}
	return p, err
}

// expect puts a payment that was closed or held back on the schedule: a call
// about it may come days late, and if the gateway cannot be asked right now
// the news must not be lost.
func (e *Engine) expect(ctx context.Context, id int64) error {
	now := e.now()
	_, err := e.c.DB.Exec(ctx, `update pay_details set next_ask_at = $2, ask_until = greatest(ask_until, $3)
		where payment_id = $1 and state in ('failed', 'rejected', 'held') and token <> ''`,
		id, now.Add(fastPace), now.Add(lingering))
	return err
}

// Webhook is a provider's call to /pay/h/{kind}/{public id}. ErrInvalid is a
// call that is not the provider's (a bad signature); ErrNotFound one that
// names no payment. nil means the news is stored; any other error asks the
// caller to send it again. The same call may come twice or days later.
func (e *Engine) Webhook(ctx context.Context, kind, public string, r *http.Request, body []byte) error {
	m, err := e.methodBy(ctx, e.c.DB, `kind = $1 and public_id = $2`, kind, public)
	if err != nil {
		return err
	}
	g, cfg, err := e.gatewayFor(m)
	if err != nil {
		return err
	}
	hook, ok := g.(gateway.Webhooks)
	if !ok {
		return ErrNotFound
	}
	orderID, ref, signed, v, err := hook.Webhook(r, body)
	if err != nil {
		return ErrInvalid
	}
	d, err := e.noticed(ctx, m, orderID, ref)
	if err != nil {
		return err
	}
	// only a signed word of a provider that answers no question counts as one
	if signed && e.drivers[kind].Info().WebhookOnly {
		_, err = e.apply(ctx, d.ID, e.signedWord(d, kind, cfg, ref, v))
		return err
	}
	if err := e.expect(ctx, d.ID); err != nil {
		return err
	}
	// ErrBusy goes back: the ask running now may have started before this news
	_, err = e.check(ctx, d.ID, []string{ref}, false)
	if errors.Is(err, ErrDecided) {
		return nil
	}
	return err
}

// noticed is the payment a notice names, by our id of the order or else by the
// provider's.
func (e *Engine) noticed(ctx context.Context, m Method, orderID, ref string) (detail, error) {
	if len(orderID) > 128 || len(ref) > 128 || orderID == "" && ref == "" {
		return detail{}, ErrNotFound
	}
	return e.scanDetail(e.c.DB.QueryRow(ctx, `select `+detailCols+` from pay_details where method_id = $1
		and (($2 <> '' and provider_order = $2) or ($2 = '' and $3 <> '' and (provider_ref = $3 or named ? $3)))
		order by payment_id desc limit 1`, m.ID, orderID, ref))
}

// signedWord holds a signed notice that does not fit the payment it names.
func (e *Engine) signedWord(d detail, kind string, cfg gateway.Config, ref string, v gateway.Verdict) gateway.Verdict {
	held := func(why string) gateway.Verdict { return gateway.Verdict{State: gateway.Held, Reason: why} }
	switch {
	case !e.same(d, kind, cfg):
		return held(HeldCredentials)
	case v.State != gateway.Paid:
		return v
	case ref != "" && d.ProviderRef != "" && ref != d.ProviderRef:
		return held(HeldOrder)
	case v.Toman != d.Price:
		return held(HeldAmount)
	}
	return v
}
