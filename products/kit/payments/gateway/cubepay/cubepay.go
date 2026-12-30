// Package cubepay drives CubePay (card-to-card and crypto) with the owner's
// token.
//
// NO OFFICIAL API REFERENCE: https://cubevps.ir/ points at
// https://github.com/cubepy/cubepay-doc, whose API-REFERENCE.md held no
// endpoints on 2026-12-27. The driver follows amo-bot (MIT),
// app/Modules/Payments/Drivers/CubePay, only. A card payment is asked by its
// authority (verify, rial), anything else by the order id (status, which is
// held when it names no amount). amo-bot takes "already verified" and a status
// without an amount as paid; here both are held for the owner. amo-bot's own
// fee fields are not offered.
package cubepay

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const (
	create = "https://cubevps.ir/pay/create-order.php"
	verify = "https://cubevps.ir/smspay/api/verify-payment.php"
	status = "https://cubevps.ir/pay/check-order-status.php"
)

var authRe = regexp.MustCompile(`^[A-Za-z0-9]{8,64}$`)

// Driver describes CubePay.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "cubepay", Fields: []gateway.Field{gwkit.Secret("token")},
			Currency: "IRT", PublicAddress: true, Page: time.Hour,
			Docs: "https://github.com/cubepy/cubepay-doc", Unproven: true,
		},
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			return &client{token: c["token"], conn: conn}
		},
	}
}

type client struct {
	token string
	conn  *gwkit.Conn
}

func (c *client) do(ctx context.Context, method, address string, in any) (gwkit.Res, error) {
	return c.conn.Do(ctx, method, address, gwkit.Req{JSON: in, Header: map[string]string{"Authorization": "Bearer " + c.token}})
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	if !strings.HasPrefix(o.ReturnURL, "https://") {
		return gateway.Page{}, c.conn.Refused("public_address", true, "")
	}
	in := map[string]any{
		"order_id": o.ID, "price_amount": o.Toman, "callback_url": o.ReturnURL,
		"redirect_after_payment": false, "description": o.Description,
	}
	if o.UserID > 0 {
		in["customer_user_id"] = o.UserID
	}
	res, err := c.do(ctx, http.MethodPost, create, in)
	if err != nil {
		return gateway.Page{}, err
	}
	if res.Body["success"] == false {
		return gateway.Page{}, c.conn.Refused("refused", false, res.Body.Message())
	}
	return c.page(res, o.Toman)
}

// page reads a created order: a card one is asked about by its authority.
func (c *client) page(res gwkit.Res, toman int64) (gateway.Page, error) {
	b := res.Body
	page := gateway.Page{URL: gwkit.PageURL(b.Str("pay_page_url"), "cubevps.ir")}
	kind := b.Str("method")
	known := kind == "card" || kind == "crypto" || kind == "choice"
	if kind == "card" {
		page.Reference = gwkit.ID(b.Str("authority"), authRe)
		known = page.Reference != ""
	}
	if res.Status != http.StatusOK || !b.Bool("success") || page.URL == "" || !known {
		return gateway.Page{}, c.conn.Unavailable("no order")
	}
	if exact, ok := b.Int("pay_amount_toman"); ok && exact > toman {
		page.Asked = exact
	}
	page.Expires = expiry(b)
	return page, nil
}

// expiry is when the page ends; zero when the answer does not say.
func expiry(b gwkit.Obj) time.Time {
	if at, err := time.Parse(time.RFC3339, b.Str("expires_at")); err == nil {
		return at
	}
	if m, ok := b.Int("expires_in_minutes"); ok && m > 0 && m <= 24*60 {
		return time.Now().Add(time.Duration(m) * time.Minute)
	}
	return time.Time{}
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	if p.Order.ID == "" || p.Order.Toman <= 0 {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	if p.Reference != "" {
		return c.verify(ctx, p)
	}
	return c.status(ctx, p)
}

// amount judges an answer's amount (rial) and order id for a payment that is
// said to be paid.
func amount(p gateway.Opened, b gwkit.Obj) gateway.Verdict {
	rial, ok := b.Int("amount")
	order := b.Str("order_id")
	switch {
	case order != "" && order != p.Order.ID:
		return gwkit.Held(gwkit.HeldOrder)
	case !ok || order == "":
		return gwkit.Held(gwkit.HeldUnproven)
	case rial != p.Order.Toman*10 && rial != gwkit.Asked(p)*10:
		return gwkit.Held(gwkit.HeldAmount)
	}
	ref := p.Reference
	if ref == "" {
		ref = gwkit.ID(b.Str("authority"), authRe)
	}
	return gwkit.Paid(ref)
}

func (c *client) verify(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	res, err := c.do(ctx, http.MethodPost, verify, map[string]any{"authority": p.Reference})
	if err != nil {
		return gateway.Verdict{}, err
	}
	b := res.Body
	state, refused := b.Str("status"), b["success"] == false
	switch {
	case res.Status == http.StatusOK && b.Bool("success") && state == "verified",
		res.Status == http.StatusConflict && state == "verified":
		return amount(p, b), nil
	case res.Status == http.StatusPaymentRequired && refused && state != "":
		return gwkit.Waiting(), nil
	case res.Status == http.StatusGone && refused && state != "":
		return gwkit.Closed(), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("not answered")
}

func (c *client) status(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	res, err := c.do(ctx, http.MethodGet, status+"?"+url.Values{"order_id": {p.Order.ID}}.Encode(), nil)
	if err != nil {
		return gateway.Verdict{}, err
	}
	b := res.Body
	if res.Status == http.StatusNotFound && b["success"] == false {
		return gwkit.Waiting(), nil
	}
	if res.Status != http.StatusOK || !b.Bool("success") {
		return gateway.Verdict{}, c.conn.Unavailable("not answered")
	}
	switch b.Str("status") {
	case "verified", "finished":
		return amount(p, b), nil
	case "expired", "failed":
		return gwkit.Closed(), nil
	case "pending", "waiting", "choosing_method":
		return gwkit.Waiting(), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unknown status")
}
