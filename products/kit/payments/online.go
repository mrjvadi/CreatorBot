package payments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// stuckOpen is how long a payment may be without a page before it counts as
// left behind by a process that died.
const stuckOpen = time.Minute

// credentials is what a payment was opened under: the secret and required
// values and whether they are the sandbox's. Only its hash is kept.
func (e *Engine) credentials(kind string, c gateway.Config) (string, bool) {
	d := e.drivers[kind]
	test := d.TestMode(c)
	var names []string
	for _, f := range d.Info().Fields {
		if f.Secret || f.Required {
			names = append(names, f.Name)
		}
	}
	slices.Sort(names)
	h := sha256.New()
	_, _ = h.Write([]byte(e.c.Instance + "\x00" + kind + "\x00" + strconv.FormatBool(test)))
	for _, n := range names {
		_, _ = h.Write([]byte("\x00" + n + "=" + c[n]))
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), test
}

func (e *Engine) gatewayFor(m Method) (gateway.Gateway, gateway.Config, error) {
	d, ok := e.drivers[m.Kind]
	if !ok {
		return nil, nil, ErrNotOffered
	}
	c, err := e.config(m)
	if err != nil {
		return nil, nil, err
	}
	g, err := d.New(c, e.c.HTTP)
	return g, c, err
}

// opening is what the first look at an online payment found.
type opening struct {
	m           Method
	d, old      detail // the new payment, or the page already there
	reuse, held bool
}

// openOnline gives the payer the payment's one page: the same one on a second
// press, a new one only after the old one was asked about.
func (e *Engine) openOnline(ctx context.Context, order string, user int64, kind string) (Opening, error) {
	for range 2 {
		var o opening
		err := e.inTx(ctx, func(tx pgx.Tx) error {
			var err error
			o, err = e.lookOnline(ctx, tx, order, user, kind)
			return err
		})
		switch {
		case err != nil:
			return Opening{}, err
		case o.held:
			return Opening{Payment: o.old.Payment}, nil
		case o.reuse:
			return Opening{Payment: o.old.Payment, URL: o.old.PageURL, Until: o.old.PageExpires}, nil
		case o.old.ID == 0:
			return e.page(ctx, o.m, o.d)
		}
		out, done, err := e.afterReplaced(ctx, order, user, o.old)
		if done || err != nil {
			return out, err
		}
	}
	return Opening{}, ErrBusy
}

// lookOnline finds the order's page, or writes the payment a new one is for.
func (e *Engine) lookOnline(ctx context.Context, tx pgx.Tx, order string, user int64, kind string) (opening, error) {
	var o opening
	due, m, amount, currency, err := e.prepare(ctx, tx, order, user, kind)
	if err != nil {
		return o, err
	}
	o.m = m
	cfg, err := e.config(m)
	if err != nil {
		return o, err
	}
	cred, test := e.credentials(kind, cfg)
	// a held page of this order: the owner looks first, no second page
	o.old, err = e.scanDetail(tx.QueryRow(ctx, `select `+detailCols+` from pay_details where order_ref = $1
		and user_id = $2 and state = 'held' and token <> '' order by payment_id desc limit 1`, order, user))
	if err == nil {
		o.held = true
		return o, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return o, err
	}
	old, found, err := e.openRow(ctx, tx, order, user, kind)
	if err != nil {
		return o, err
	}
	o.old = old
	if found {
		switch {
		case old.PageURL == "" && e.now().Sub(old.CreatedAt) < stuckOpen:
			return o, ErrBusy
		case old.PageURL != "" && old.Price == due.Amount && old.CredPrint == cred && e.now().Before(old.PageExpires):
			o.reuse = true
		}
		return o, nil
	}
	o.old = detail{}
	o.d = e.newDetail(order, user, m, due, amount, currency)
	o.d.Token, o.d.CredPrint, o.d.Test = token(), cred, test
	return o, e.createOnline(ctx, tx, &o.d)
}

// createOnline writes a new payment with the number the provider knows it by.
func (e *Engine) createOnline(ctx context.Context, tx pgx.Tx, d *detail) error {
	id, err := e.c.Orders.Record(ctx, tx, d.Payment, "")
	if err != nil {
		return err
	}
	if id <= 0 {
		return errors.New("payments: the product made no payment row")
	}
	d.ID, d.Code = id, e.c.Codes.Code(id)
	d.ProviderOrder = strconv.FormatInt(id, 10) + strconv.Itoa(100000+pick(900000))
	if err := e.insertDetail(ctx, tx, *d); err != nil {
		return err
	}
	return e.event(ctx, tx, d.ID, EventOpened, d.User, d.Kind)
}

// afterReplaced retires the old page and says whether that already answers the
// payer; if not, a new page is made.
func (e *Engine) afterReplaced(ctx context.Context, order string, user int64, old detail) (Opening, bool, error) {
	if err := e.replace(ctx, old); err != nil {
		return Opening{}, true, err
	}
	if p, ok := e.earlierSettled(ctx, order, user, old.ID); ok {
		return Opening{Payment: p}, true, nil
	}
	p, err := e.Payment(ctx, old.ID)
	switch {
	case err != nil:
		return Opening{}, true, err
	case p.State == Paid || p.State == Held:
		return Opening{Payment: p}, true, nil
	case p.State == Open && p.MoneyIn:
		return Opening{Payment: p, URL: old.PageURL, Until: old.PageExpires}, true, nil
	}
	return Opening{}, false, nil
}

// page asks the provider for the page of a new payment.
func (e *Engine) page(ctx context.Context, m Method, d detail) (Opening, error) {
	info := e.drivers[m.Kind].Info()
	amount := ""
	if info.Currency == "USD" {
		rate := e.usdRate(ctx, m)
		if rate <= 0 {
			_, _, _ = e.Close(ctx, d.ID, 0)
			return Opening{}, ErrNotOffered
		}
		amount = dollars(d.Price, rate)
		d.Kept = map[string]string{keptAmount: amount}
	}
	pg, err := e.askPage(ctx, m, d)
	if err != nil {
		return Opening{}, err
	}
	return e.keepPage(ctx, d, info, pg, amount)
}

// askPage gets a page from the provider; a payment that gets none is closed.
func (e *Engine) askPage(ctx context.Context, m Method, d detail) (gateway.Page, error) {
	g, _, err := e.gatewayFor(m)
	var pg gateway.Page
	if err == nil {
		pg, err = g.Open(ctx, e.order(m, d))
	}
	if err == nil && (pg.URL == "" || len(pg.URL) > 2048) {
		err = gateway.ErrUnavailable
	}
	if err == nil {
		return pg, nil
	}
	code := "unavailable"
	var r *gateway.Refused
	if errors.As(err, &r) {
		code = "refused:" + r.Code
		if r.Setup {
			e.setupProblem(context.WithoutCancel(ctx), m, r.Msg)
		}
	}
	e.c.Log.Warn("payments: the gateway opened no page", "kind", m.Kind, "payment", d.ID, "why", code)
	_, _, _ = e.Close(context.WithoutCancel(ctx), d.ID, 0)
	return pg, errors.Join(ErrGateway, err)
}

// keepPage writes the page down and schedules the asking.
func (e *Engine) keepPage(ctx context.Context, d detail, info gateway.Info, pg gateway.Page, amount string) (Opening, error) {
	now := e.now()
	if pg.Expires.IsZero() {
		pg.Expires = now.Add(max(info.Page, 15*time.Minute))
	}
	if pg.Asked <= 0 {
		pg.Asked = d.Price
	}
	kept := map[string]string{}
	maps.Copy(kept, pg.Kept)
	if amount != "" {
		kept[keptAmount] = amount
	}
	raw, _ := json.Marshal(kept)
	tag, err := e.c.DB.Exec(ctx, `update pay_details set page_url = $2, page_expires = $3, provider_ref = $4, kept = $5,
		provider_asked = $6, asked_minor = $6, asked_currency = $7, next_ask_at = $8, ask_until = $9, updated_at = $10
		where payment_id = $1 and state = 'open'`, d.ID, pg.URL, pg.Expires, pg.Reference, raw, pg.Asked, d.Currency,
		now.Add(fastPace), pg.Expires.Add(max(info.MoneyBack, lingering)), now)
	if err != nil {
		return Opening{}, err
	}
	if tag.RowsAffected() == 0 {
		return Opening{}, ErrBusy
	}
	d.Asked = pg.Asked
	return Opening{Payment: d.Payment, URL: pg.URL, Until: pg.Expires}, nil
}

// replace deals with a page a new one is wanted for. One that was never shown
// is closed. One that was is asked about first, and then stays open beside the
// new one until its time ends: money sent to it is still found, and a gateway
// that says nothing ends as held, not as failed.
func (e *Engine) replace(ctx context.Context, old detail) error {
	if old.PageURL == "" {
		_, _, err := e.Close(ctx, old.ID, 0)
		if errors.Is(err, ErrState) {
			err = nil
		}
		return err
	}
	p, err := e.Check(ctx, old.ID)
	if err != nil {
		return err
	}
	if p.State != Open || p.MoneyIn {
		return nil
	}
	_, err = e.c.DB.Exec(ctx, `update pay_details set superseded = true where payment_id = $1`, old.ID)
	return err
}

// earlierSettled asks about the order's older pages before one more is made:
// money may have gone to one of them.
func (e *Engine) earlierSettled(ctx context.Context, order string, user, except int64) (Payment, bool) {
	for _, id := range e.ids(ctx, `select payment_id from pay_details where order_ref = $1 and user_id = $2
		and state = 'open' and superseded and token <> '' and payment_id <> $3 order by payment_id desc limit 3`, order, user, except) {
		if p, err := e.Check(ctx, id); err == nil && (p.State == Paid || p.State == Held) {
			return p, true
		}
	}
	return Payment{}, false
}
