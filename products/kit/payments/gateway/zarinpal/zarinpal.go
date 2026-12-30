// Package zarinpal drives Zarinpal's v4 API with the owner's merchant id.
//
// Document (official, read 2026-12-27):
// https://www.zarinpal.com/docs/paymentGateway/connectToGateway.html
// Sandbox host and error codes: https://docs.zarinpal.com/paymentGateway/sandBox.html
// and errorList.html (read 2026-11-02 for the uploader driver this is ported
// from). Amounts are sent in rial with currency "IRR". verify.json is the one
// call used to ask: it holds the amount itself (-50), so 101 "verified before"
// is paid. amo-bot also asks inquiry.json and sends metadata auto_verify; the
// documents above name neither, so neither is used.
//
// Partly ported from amo-bot (MIT), app/Modules/Payments/Drivers/Zarinpal.
package zarinpal

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const (
	live    = "https://payment.zarinpal.com"
	sandbox = "https://sandbox.zarinpal.com"
)

var authorityRe = regexp.MustCompile(`^[A-Za-z0-9]{10,64}$`)

// Driver describes Zarinpal.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind:   "zarinpal",
			Fields: []gateway.Field{gwkit.Secret("merchant_id"), gwkit.Switch("sandbox")},
			// -9: 100 to 100,000,000 toman.
			Min: 100, Max: 100_000_000, Currency: "IRT", PublicAddress: true, Page: 15 * time.Minute,
			Docs: "https://www.zarinpal.com/docs/paymentGateway/connectToGateway.html",
		},
		Sandbox: func(c gateway.Config) bool { return gwkit.On(c, "sandbox") },
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			base := live
			if gwkit.On(c, "sandbox") {
				base = sandbox
			}
			return &client{merchant: c["merchant_id"], base: base, conn: conn}
		},
	}
}

type client struct {
	merchant, base string
	conn           *gwkit.Conn
}

func (c *client) post(ctx context.Context, path string, in map[string]any) (data gwkit.Obj, code int, msg string, err error) {
	in["merchant_id"] = c.merchant
	res, err := c.conn.Do(ctx, http.MethodPost, c.base+"/pg/v4/payment/"+path, gwkit.Req{JSON: in})
	if err != nil {
		return nil, 0, "", err
	}
	// A failure has "data": [] and "errors": {code, message}.
	e := res.Body.Obj("errors")
	code, _ = e.Code("code")
	if code == 0 {
		code, _ = res.Body.Obj("data").Code("code")
	}
	if code == 0 {
		return nil, 0, "", c.conn.Unavailable("answer without a code")
	}
	return res.Body.Obj("data"), code, e.Str("message"), nil
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	rial, ok := gwkit.Rial(o.Toman)
	if !ok {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	data, code, msg, err := c.post(ctx, "request.json", map[string]any{
		"amount": rial, "currency": "IRR", "description": gwkit.Text(o.Description, 500),
		"callback_url": o.ReturnURL, "metadata": map[string]string{"order_id": o.ID},
	})
	if err != nil {
		return gateway.Page{}, err
	}
	if code != 100 {
		setup := code == -10 || code == -11 || code <= -13 && code >= -19
		return gateway.Page{}, c.conn.Refused("zarinpal", setup, msg)
	}
	authority := gwkit.ID(data.Str("authority"), authorityRe)
	if authority == "" {
		return gateway.Page{}, c.conn.Unavailable("no authority")
	}
	return gateway.Page{URL: c.base + "/pg/StartPay/" + authority, Reference: authority}, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	rial, ok := gwkit.Rial(gwkit.Asked(p))
	if !ok || gwkit.ID(p.Reference, authorityRe) == "" {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	data, code, _, err := c.post(ctx, "verify.json", map[string]any{"amount": rial, "authority": p.Reference})
	switch {
	case err != nil:
		return gateway.Verdict{}, err
	case code == 100 || code == 101:
		ref := data.Text("ref_id")
		if strings.TrimSpace(ref) == "" {
			ref = p.Reference
		}
		return gwkit.Paid(ref), nil
	case code == -50:
		return gwkit.Held(gwkit.HeldAmount), nil
	case code == -51:
		return gwkit.Waiting(), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unexpected code")
}
