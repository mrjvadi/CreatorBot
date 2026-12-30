// Package aban drives AbanGateway (card-to-card matched by the bank's text)
// with the owner's key.
//
// Documents (official, read 2026-12-27): https://abangateway.ir/docs/api and
// https://github.com/AbanGateway/docs (api/webhooks.md). Invoices are asked in
// rial; the payer transfers payable_rial, a few rial more. verify consumes the
// payment: "already_verified" is paid when the invoice itself, read just
// before, names our order and amount. Keys starting ag_test_ are the sandbox.
// Without a public address it is asked by polling.
//
// Partly ported from amo-bot (MIT), app/Modules/Payments/Drivers/Aban.
package aban

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const (
	invoices    = "https://api.abangateway.ir/api/v1/invoices"
	pageMinutes = 30
	testPrefix  = "ag_test_"
)

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)

func test(c gateway.Config) bool { return strings.HasPrefix(gwkit.Value(c, "api_key"), testPrefix) }

// Driver describes AbanGateway.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "aban",
			Fields: []gateway.Field{
				gwkit.Secret("api_key"),
				{Name: "webhook_secret", Secret: true, Kind: "text", Max: 512},
			},
			Currency: "IRT", Page: pageMinutes * time.Minute,
			Docs: "https://abangateway.ir/docs/api",
		},
		Sandbox: test,
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			return &client{key: c["api_key"], hook: c["webhook_secret"], conn: conn}
		},
	}
}

type client struct {
	key, hook string
	conn      *gwkit.Conn
}

func (c *client) do(ctx context.Context, method, url string, in any) (gwkit.Res, error) {
	return c.conn.Do(ctx, method, url, gwkit.Req{JSON: in, Header: map[string]string{"Authorization": "Bearer " + c.key}})
}

func errorCode(b gwkit.Obj) string { return b.Obj("error").Str("code") }

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	rial, ok := gwkit.Rial(o.Toman)
	if !ok {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	in := map[string]any{"amount_rial": rial, "order_id": o.ID, "description": gwkit.Text(o.Description, 1000), "expiry_minutes": pageMinutes}
	// Only an https address the internet reaches is taken.
	if strings.HasPrefix(o.WebhookURL, "https://") {
		in["callback_url"] = o.WebhookURL
	}
	if strings.HasPrefix(o.ReturnURL, "https://") {
		in["return_url"] = o.ReturnURL
	}
	res, err := c.do(ctx, http.MethodPost, invoices, in)
	if err != nil {
		return gateway.Page{}, err
	}
	if code := errorCode(res.Body); code != "" {
		setup := code == "no_card_registered" || code == "unsafe_callback_url" || code == "insufficient_fee_wallet"
		return gateway.Page{}, c.conn.Refused(code, setup, res.Body.Message())
	}
	return c.page(res, rial)
}

// page reads a created invoice.
func (c *client) page(res gwkit.Res, rial int64) (gateway.Page, error) {
	id := gwkit.ID(res.Body.Str("invoice_id"), idRe)
	url := gwkit.PageURL(res.Body.Str("payment_url"), "abangateway.ir")
	amount, _ := res.Body.Int("amount_rial")
	payable, _ := res.Body.Int("payable_rial")
	// The same order id again is the first invoice as it stands.
	if !res.OK() || id == "" || url == "" || amount != rial || payable < rial || res.Body.Str("status") != "pending" {
		return gateway.Page{}, c.conn.Unavailable("no pending invoice")
	}
	page := gateway.Page{URL: url, Reference: id, Asked: gwkit.Toman(payable)}
	if at, err := time.Parse(time.RFC3339, res.Body.Str("expires_at")); err == nil {
		page.Expires = at
	}
	return page, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	rial, ok := gwkit.Rial(p.Order.Toman)
	if !ok || gwkit.ID(p.Reference, idRe) == "" {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	res, err := c.do(ctx, http.MethodGet, invoices+"/"+p.Reference, nil)
	if err != nil {
		return gateway.Verdict{}, err
	}
	if res.Status != http.StatusOK {
		return gateway.Verdict{}, c.conn.Unavailable("invoice not read")
	}
	switch res.Body.Str("status") {
	case "pending":
		return gwkit.Waiting(), nil
	case "partially_paid":
		return gwkit.MoneyIn(), nil
	case "expired", "cancelled":
		return gwkit.Closed(), nil
	case "paid":
		if why := other(p, res.Body, rial, true); why != "" {
			return gwkit.Held(why), nil
		}
		return c.claim(ctx, p, rial)
	}
	return gateway.Verdict{}, c.conn.Unavailable("unknown status")
}

// other says how an answer is not about this payment; all asks for the amount.
func other(p gateway.Opened, b gwkit.Obj, rial int64, all bool) string {
	amount, ok := b.Int("amount_rial")
	switch order := b.Str("order_id"); {
	case order != "" && order != p.Order.ID:
		return gwkit.HeldOrder
	case ok && amount != rial:
		return gwkit.HeldAmount
	case all && (!ok || order == ""):
		return gwkit.HeldUnproven
	}
	return ""
}

func (c *client) claim(ctx context.Context, p gateway.Opened, rial int64) (gateway.Verdict, error) {
	res, err := c.do(ctx, http.MethodPost, invoices+"/"+p.Reference+"/verify", map[string]any{})
	if err != nil {
		return gateway.Verdict{}, err
	}
	switch code := errorCode(res.Body); {
	case res.Status == http.StatusOK && res.Body.Bool("verified"):
		if why := other(p, res.Body, rial, false); why != "" {
			return gwkit.Held(why), nil
		}
		return gwkit.Paid(p.Reference), nil
	case res.Status == http.StatusConflict && code == "already_verified":
		return gwkit.Paid(p.Reference), nil
	case res.Status == http.StatusPaymentRequired && code == "not_yet_paid":
		return gwkit.Waiting(), nil
	case res.Status == http.StatusGone && code != "":
		return gwkit.Closed(), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("not verified")
}

// Webhook names the payment of a notice; the invoice is then read.
func (c *client) Webhook(r *http.Request, body []byte) (orderID, reference string, signed bool, v gateway.Verdict, err error) {
	if c.hook != "" && !gwkit.SignedSHA256(c.hook, body, r.Header.Get("X-Signature")) {
		return "", "", false, v, errors.New("aban: bad notice signature")
	}
	b := gwkit.Parse(body)
	if b == nil {
		return "", "", false, v, errors.New("aban: unreadable notice")
	}
	return b.Str("order_id"), gwkit.ID(b.Str("invoice_id"), idRe), false, v, nil
}

// Test reads an invoice that cannot exist: a good key gets "not found".
func (c *client) Test(ctx context.Context) error {
	res, err := c.do(ctx, http.MethodGet, invoices+"/connection-test", nil)
	if err != nil {
		return err
	}
	if res.Status != http.StatusNotFound {
		return c.conn.Unavailable("unexpected answer")
	}
	return nil
}
