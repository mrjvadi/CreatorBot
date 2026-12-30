// Package rialit drives Rialit with the owner's API key. Its payer is a
// Telegram account.
//
// NO OFFICIAL DOCUMENT could be reached on 2026-12-27 (rialit.io/docs is 404
// and a search found nothing). The driver follows amo-bot (MIT),
// app/Modules/Payments/Drivers/Rialit, only. Its webhook is not signed and only
// names a payment; it is set in Rialit's panel, and polling works without it.
package rialit

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const (
	api  = "https://api.rialit.io/api/v1"
	page = "https://pay.rialit.io/v1/"
)

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// Driver describes Rialit.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "rialit", Fields: []gateway.Field{gwkit.Secret("api_key")},
			Currency: "IRT", Page: 30 * time.Minute,
			Docs: "https://rialit.io/", Unproven: true,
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

// do answers the fields of "data" when the answer has them there.
func (c *client) do(ctx context.Context, method, path string, in any) (gwkit.Res, gwkit.Obj, error) {
	res, err := c.conn.Do(ctx, method, api+path, gwkit.Req{JSON: in, Header: map[string]string{"Authorization": "Bearer " + c.key}})
	if data := res.Body.Obj("data"); len(data) > 0 {
		return res, data, err
	}
	return res, res.Body, err
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 || o.UserID <= 0 {
		return gateway.Page{}, c.conn.Refused("payer", false, "")
	}
	res, said, err := c.do(ctx, http.MethodPost, "/send", map[string]any{"amount": o.Toman, "order_id": o.ID, "payer_id": o.UserID})
	if err != nil {
		return gateway.Page{}, err
	}
	if res.Status == http.StatusBadRequest {
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(res.Status), false, res.Body.Message())
	}
	token := gwkit.ID(said.Str("token"), tokenRe)
	asked, ok := said.Int("payer_amount")
	amount, named := said.Int("amount")
	// A payer asked less than the price would have it settled all the same.
	if !res.OK() || token == "" || !ok || asked < o.Toman || named && amount != o.Toman {
		return gateway.Page{}, c.conn.Unavailable("no payment")
	}
	out := gateway.Page{URL: page + token, Reference: token, Asked: asked}
	if at, err := time.Parse(time.RFC3339, said.Str("expires_at")); err == nil {
		out.Expires = at
	}
	return out, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	if gwkit.ID(p.Reference, tokenRe) == "" {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	res, said, err := c.do(ctx, http.MethodGet, "/status/"+p.Reference, nil)
	if err != nil {
		return gateway.Verdict{}, err
	}
	if res.Status != http.StatusOK {
		return gateway.Verdict{}, c.conn.Unavailable("not answered")
	}
	switch said.Str("status") {
	case "pending":
		return gwkit.Waiting(), nil
	case "expired", "cancelled":
		return gwkit.Closed(), nil
	case "paid":
		amount, ok := said.Int("amount")
		switch order := said.Text("order_id"); {
		case order != "" && order != p.Order.ID:
			return gwkit.Held(gwkit.HeldOrder), nil
		case order == "" || !ok:
			return gwkit.Held(gwkit.HeldUnproven), nil
		case amount != p.Order.Toman:
			return gwkit.Held(gwkit.HeldAmount), nil
		}
		return gwkit.Paid(p.Reference), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unknown status")
}

// Webhook names the payment of an event; the status is then asked.
func (c *client) Webhook(r *http.Request, body []byte) (orderID, reference string, signed bool, v gateway.Verdict, err error) {
	b := gwkit.Parse(body)
	kind, delivery := b.Str("type"), b.Str("event_id")
	if kind == "" || delivery == "" || r.Header.Get("X-Rialit-Event") != kind || r.Header.Get("X-Rialit-Delivery") != delivery {
		return "", "", false, v, errors.New("rialit: not an event")
	}
	return "", gwkit.ID(b.Obj("data").Str("id"), tokenRe), false, v, nil
}
