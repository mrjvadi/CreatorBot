// Package nextpay drives NextPay's web service with the owner's API key.
//
// No official document could be reached on 2026-12-27 (nextpay.org/nx/docs:
// the fetch was refused). The driver follows amo-bot (MIT),
// app/Modules/Payments/Drivers/NextPay, which cites that page: form POST
// nx/gateway/token (code -1 = issued) and nx/gateway/verify (0 paid, -1 not
// paid yet, -3 at the bank, -2/-4 refused, -24 other amount). Money that is not
// verified within 10 minutes goes back to the payer. There is no sandbox.
// The amount of a paid answer must be exactly the one asked: amo-bot also
// accepts NextPay's payer fee on top, which would be held here.
package nextpay

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const base = "https://nextpay.org/nx/gateway"

var transRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// Driver describes NextPay.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "nextpay", Fields: []gateway.Field{gwkit.Secret("api_key")},
			Currency: "IRT", PublicAddress: true,
			Page: 20 * time.Minute, MoneyBack: 12 * time.Minute,
			Docs: "https://nextpay.org/nx/docs", Unproven: true,
		},
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			return &client{key: c["api_key"], conn: conn}
		},
	}
}

type client struct {
	key  string
	conn *gwkit.Conn
}

// post returns the answer of a 2xx call with a code; anything else is no word.
func (c *client) post(ctx context.Context, path string, form url.Values) (gwkit.Obj, int, error) {
	form.Set("api_key", c.key)
	form.Set("currency", "IRT")
	res, err := c.conn.Do(ctx, http.MethodPost, base+path, gwkit.Req{Form: form})
	if err != nil {
		return nil, 0, err
	}
	code, ok := res.Body.Code("code")
	if !ok || !res.OK() {
		return nil, 0, c.conn.Unavailable("answer without a code")
	}
	return res.Body, code, nil
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	body, code, err := c.post(ctx, "/token", url.Values{
		"order_id": {o.ID}, "amount": {strconv.FormatInt(o.Toman, 10)},
		"callback_uri": {o.ReturnURL}, "payer_desc": {gwkit.Text(o.Description, 150)},
	})
	if err != nil {
		return gateway.Page{}, err
	}
	if code != -1 {
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(code), setupCode(code), body.Message())
	}
	id := gwkit.ID(body.Str("trans_id"), transRe)
	if id == "" {
		return gateway.Page{}, c.conn.Unavailable("no transaction id")
	}
	return gateway.Page{URL: base + "/payment/" + id, Reference: id}, nil
}

// setupCode: the key, the account or the callback address must be fixed.
func setupCode(code int) bool {
	switch code {
	case -20, -32, -33, -35, -39, -40, -47, -73:
		return true
	}
	return code == -31 || code <= -48 && code >= -52
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	want := gwkit.Asked(p)
	if gwkit.ID(p.Reference, transRe) == "" || want <= 0 {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	body, code, err := c.post(ctx, "/verify", url.Values{"trans_id": {p.Reference}, "amount": {strconv.FormatInt(want, 10)}})
	if err != nil {
		return gateway.Verdict{}, err
	}
	switch code {
	case 0:
		return paid(p, want, body), nil
	case -1:
		return gwkit.Waiting(), nil
	case -3:
		return gwkit.MoneyIn(), nil
	case -2, -4:
		return gwkit.Closed(), nil
	case -24:
		v := gwkit.Held(gwkit.HeldAmount)
		v.Returned = true
		return v, nil
	case -25, -49:
		return gwkit.Held(gwkit.HeldUnproven), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unexpected code " + strconv.Itoa(code))
}

func paid(p gateway.Opened, want int64, body gwkit.Obj) gateway.Verdict {
	if o := body.Text("order_id"); o != "" && o != p.Order.ID {
		return gwkit.Held(gwkit.HeldOrder)
	}
	switch amount, ok := body.Int("amount"); {
	case !ok:
		return gwkit.Held(gwkit.HeldUnproven)
	case amount != want:
		return gwkit.Held(gwkit.HeldAmount)
	}
	ref := body.Text("Shaparak_Ref_Id")
	if ref == "" {
		ref = p.Reference
	}
	return gwkit.Paid(ref)
}
