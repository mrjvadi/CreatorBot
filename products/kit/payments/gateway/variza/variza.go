// Package variza drives Variza (card-to-card) with the owner's API key. It
// answers no question about a payment: only its signed webhook counts.
//
// Document (official, read 2026-12-27): https://variza.ir/docs (POST
// /api/v1/pay in toman, at least 1,000, https return address; webhook
// payment.paid with X-Webhook-Signature "sha256=" HMAC-SHA256 of the raw body).
// The owner sets the bot's webhook address as the gateway's callback_url in
// Variza's panel.
//
// Partly ported from amo-bot (MIT), app/Modules/Payments/Drivers/Variza.
package variza

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const pay = "https://variza.ir/api/v1/pay"

var (
	slugRe = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)
	cardRe = regexp.MustCompile(`^(|random|variza|\d{4})$`)
)

// Driver describes Variza.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "variza",
			Fields: []gateway.Field{
				gwkit.Secret("api_key"), gwkit.Secret("webhook_secret"),
				{Name: "card", Kind: "text", Max: 6},
			},
			Min: 1000, Currency: "IRT", PublicAddress: true, WebhookOnly: true, Page: 30 * time.Minute,
			Docs: "https://variza.ir/docs",
		},
		Extra: func(c gateway.Config) error {
			if !cardRe.MatchString(gwkit.Value(c, "card")) {
				return gwkit.FieldError("card", "random, variza or four digits")
			}
			return nil
		},
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			return &client{key: c["api_key"], secret: c["webhook_secret"], card: c["card"], conn: conn}
		},
	}
}

type client struct {
	key, secret, card string
	conn              *gwkit.Conn
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	if !strings.HasPrefix(o.ReturnURL, "https://") {
		return gateway.Page{}, c.conn.Refused("public_address", true, "")
	}
	in := map[string]any{"amount": o.Toman, "return_url": o.ReturnURL, "title": o.Description, "expires_in": "30m"}
	if c.card != "" {
		in["card_last_4"] = c.card
	}
	res, err := c.conn.Do(ctx, http.MethodPost, pay, gwkit.Req{JSON: in, Header: map[string]string{"Authorization": "Bearer " + c.key}})
	if err != nil {
		return gateway.Page{}, err
	}
	if res.Status == http.StatusUnprocessableEntity {
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(res.Status), true, res.Body.Message())
	}
	slug := gwkit.ID(res.Body.Str("slug"), slugRe)
	url := gwkit.PageURL(res.Body.Str("pay_url"), "variza.ir")
	if !res.OK() || slug == "" || url == "" {
		return gateway.Page{}, c.conn.Unavailable("no payment link")
	}
	page := gateway.Page{URL: url, Reference: slug}
	if at, err := time.Parse(time.RFC3339, res.Body.Str("expires_at")); err == nil {
		page.Expires = at
	}
	return page, nil
}

// Check has nothing to ask: the webhook is the only word.
func (c *client) Check(context.Context, gateway.Opened) (gateway.Verdict, error) {
	return gwkit.Unasked(), nil
}

// Webhook is Variza's word on a link, believed only with a valid signature.
func (c *client) Webhook(r *http.Request, body []byte) (orderID, reference string, signed bool, v gateway.Verdict, err error) {
	sig, ok := strings.CutPrefix(r.Header.Get("X-Webhook-Signature"), "sha256=")
	if !ok || !gwkit.SignedSHA256(c.secret, body, sig) {
		return "", "", false, v, errors.New("variza: bad webhook signature")
	}
	b := gwkit.Parse(body)
	slug := gwkit.ID(b.Str("slug"), slugRe)
	if b.Str("event") != "payment.paid" || b.Str("status") != "paid" || slug == "" {
		return "", "", true, v, nil
	}
	base, baseOK := b.Int("base_amount")
	amount, amountOK := b.Int("amount")
	v = gwkit.Paid(slug)
	if !baseOK || !amountOK || amount < base {
		v = gwkit.Held(gwkit.HeldAmount)
		v.Reference = slug
	}
	v.Toman = base
	return "", slug, true, v, nil
}
