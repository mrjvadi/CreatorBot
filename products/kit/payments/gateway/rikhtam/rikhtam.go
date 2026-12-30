// Package rikhtam drives Rikhtam's crypto payments with the gateway's security
// key.
//
// Document (official, read 2026-12-27): https://rikhtam.com/docs.php
// (api.php: crypto_create, crypto_status with new wait paid expired canceled;
// notices carry the key itself, no signature, so they only name a payment).
// The invoice is made with our amount and asked by its id; the status answer
// is not documented to repeat the amount or the order, so only an order id
// that differs holds it.
//
// Partly ported from amo-bot (MIT), app/Modules/Payments/Drivers/Rikhtam.
package rikhtam

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const api = "https://rikhtam.com/api.php"

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Driver describes Rikhtam's crypto gateway.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "rikhtam", Fields: []gateway.Field{gwkit.Secret("key"), {Name: "coin", Kind: "text", Max: 20}},
			Currency: "IRT", Page: time.Hour,
			Docs: "https://rikhtam.com/docs.php",
		},
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			return &client{key: c["key"], coin: c["coin"], conn: conn}
		},
	}
}

type client struct {
	key, coin string
	conn      *gwkit.Conn
}

func (c *client) call(ctx context.Context, action string, in map[string]any) (gwkit.Res, error) {
	in["a"], in["secret"] = action, c.key
	return c.conn.Do(ctx, http.MethodPost, api, gwkit.Req{JSON: in})
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	in := map[string]any{"order_id": o.ID, "amount": o.Toman, "currency": "IRT", "title": gwkit.Text(o.Description, 100)}
	if c.coin != "" {
		in["coin"] = c.coin
	}
	if strings.HasPrefix(o.ReturnURL, "https://") {
		in["return_url"] = o.ReturnURL
	}
	res, err := c.call(ctx, "crypto_create", in)
	if err != nil {
		return gateway.Page{}, err
	}
	if res.Body["ok"] == false {
		return gateway.Page{}, c.conn.Refused(res.Body.Str("code"), false, res.Body.Message())
	}
	id := gwkit.ID(res.Body.Text("invoice_id"), idRe)
	url := gwkit.PageURL(res.Body.Str("pay_url"), "rikhtam.com")
	if res.Status != http.StatusOK || !res.Body.Bool("ok") || id == "" || url == "" {
		return gateway.Page{}, c.conn.Unavailable("no invoice")
	}
	return gateway.Page{URL: url, Reference: id}, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	if gwkit.ID(p.Reference, idRe) == "" {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	res, err := c.call(ctx, "crypto_status", map[string]any{"invoice_id": p.Reference})
	if err != nil {
		return gateway.Verdict{}, err
	}
	b := res.Body
	if res.Status != http.StatusOK || !b.Bool("ok") {
		return gateway.Verdict{}, c.conn.Unavailable("not answered")
	}
	if order, id := b.Text("order_id"), b.Text("invoice_id"); order != "" && order != p.Order.ID || id != "" && id != p.Reference {
		return gwkit.Held(gwkit.HeldOrder), nil
	}
	switch b.Str("status") {
	case "paid":
		return gwkit.Paid(p.Reference), nil
	case "new", "wait":
		return gwkit.Waiting(), nil
	case "expired", "canceled":
		return gwkit.Closed(), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unknown status")
}

// Webhook names the payment of a notice that carries the key.
func (c *client) Webhook(_ *http.Request, body []byte) (orderID, reference string, signed bool, v gateway.Verdict, err error) {
	b := gwkit.Parse(body)
	if b == nil {
		form, ferr := url.ParseQuery(string(body))
		if ferr != nil {
			return "", "", false, v, errors.New("rikhtam: unreadable notice")
		}
		b = gwkit.Obj{}
		for k := range form {
			b[k] = form.Get(k)
		}
	}
	if !gwkit.Same(c.key, b.Str("key")) {
		return "", "", false, v, errors.New("rikhtam: wrong key")
	}
	return b.Text("order_id"), gwkit.ID(b.Text("invoice_id"), idRe), false, v, nil
}

// Test lists the waiting deposits: it moves nothing and refuses a wrong key.
func (c *client) Test(ctx context.Context) error {
	res, err := c.call(ctx, "bg_pending", map[string]any{})
	if err != nil {
		return err
	}
	if res.Status != http.StatusOK || res.Body["ok"] == false {
		return c.conn.Unavailable("not answered")
	}
	return nil
}
