// Package atlaspay drives AtlasPay with the owner's API key; its page is a
// Telegram link.
//
// NO OFFICIAL DOCUMENT: on 2026-12-27 https://atlaspay.space/ showed a parked
// domain and a search found no reference. The driver follows amo-bot (MIT),
// app/Modules/Payments/Drivers/AtlasPay, only. Check that the service still
// exists before switching it on. It is asked by polling; its webhook is not
// used because its body is not documented.
package atlaspay

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const orders = "https://api.atlaspay.space/api/v1/orders"

var idRe = regexp.MustCompile(`^[1-9]\d{0,17}$`)

// Driver describes AtlasPay.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "atlaspay", Fields: []gateway.Field{gwkit.Secret("api_key")},
			Currency: "IRT", Page: 20 * time.Minute,
			Docs: "https://atlaspay.space/",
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

func (c *client) post(ctx context.Context, url string, in any) (gwkit.Res, error) {
	return c.conn.Do(ctx, http.MethodPost, url, gwkit.Req{JSON: in, Header: map[string]string{"X-API-Key": c.key}})
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	in := map[string]any{"merchantOrderRef": o.ID, "baseAmountToman": o.Toman}
	if o.UserID > 0 {
		in["customerTelegramId"] = o.UserID
	}
	res, err := c.post(ctx, orders, in)
	if err != nil {
		return gateway.Page{}, err
	}
	if res.Status == http.StatusBadRequest || res.Status == http.StatusUnprocessableEntity {
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(res.Status), false, res.Body.Message())
	}
	id := gwkit.ID(res.Body.Text("orderId"), idRe)
	url := gwkit.PageURL(res.Body.Str("customerStartLink"), "t.me")
	total, ok := res.Body.Int("totalAmountToman")
	if !res.OK() || id == "" || url == "" || !ok || total < o.Toman {
		return gateway.Page{}, c.conn.Unavailable("no order")
	}
	page := gateway.Page{URL: url, Reference: id, Asked: total}
	if at, err := time.Parse(time.RFC3339, res.Body.Str("paymentDeadlineAt")); err == nil {
		page.Expires = at
	}
	return page, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	if gwkit.ID(p.Reference, idRe) == "" {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	res, err := c.post(ctx, orders+"/"+p.Reference+"/verify", map[string]any{})
	if err != nil {
		return gateway.Verdict{}, err
	}
	b := res.Body
	if res.Status != http.StatusOK || b["success"] == false {
		return gateway.Verdict{}, c.conn.Unavailable("not answered")
	}
	state := b.Str("status")
	paid, said := b["paid"].(bool)
	if !said {
		paid = state == "confirmed" || state == "settled"
	}
	if paid {
		return result(p, b), nil
	}
	if v, known := unpaid(state); known {
		return v, nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unknown status")
}

// unpaid reads the status of an order that is not paid.
func unpaid(state string) (gateway.Verdict, bool) {
	switch state {
	case "rejected", "expired", "cancelled":
		return gwkit.Closed(), true
	case "awaiting_payment":
		return gwkit.Waiting(), true
	case "admin_review", "underpaid_review", "underpaid_awaiting_remainder":
		return gwkit.MoneyIn(), true
	}
	return gateway.Verdict{}, false
}

func result(p gateway.Opened, b gwkit.Obj) gateway.Verdict {
	if m := b["requiresManualDelivery"]; m != nil && m != false {
		return gwkit.Held(gwkit.HeldPartial)
	}
	total, ok := b.Int("totalAmountToman")
	switch ref := b.Str("merchantOrderRef"); {
	case ref != "" && ref != p.Order.ID:
		return gwkit.Held(gwkit.HeldOrder)
	case ref == "" || !ok:
		return gwkit.Held(gwkit.HeldUnproven)
	case total != gwkit.Asked(p):
		return gwkit.Held(gwkit.HeldAmount)
	}
	if code := b.Str("trackingCode"); code != "" {
		return gwkit.Paid(code)
	}
	return gwkit.Paid(p.Reference)
}
