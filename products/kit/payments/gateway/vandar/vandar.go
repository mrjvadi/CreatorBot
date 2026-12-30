// Package vandar drives Vandar's IPG (api/v4) with the owner's API key.
//
// Documents (official, read 2026-12-27):
// https://docs.vandar.io/ipg_service/ipg/verify (verify fields; the payer may
// cover the fee, which is then added to "amount") and the IPG overview of the
// same site (send, transaction, rial, transaction codes 0 1 2 3 4, expiry 20
// minutes after the payer was redirected). The send and transaction pages
// themselves timed out that day; their fields follow amo-bot (MIT),
// app/Modules/Payments/Drivers/Vandar. Vandar has no sandbox.
//
// Money not verified within 20 minutes goes back to the payer. A paid amount is
// accepted when it is the one asked, or that plus exactly the fee Vandar names.
package vandar

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const (
	api   = "https://ipg.vandar.io/api/v4"
	start = "https://ipg.vandar.io/v4/"
	// callbackMost is the longest return address Vandar takes.
	callbackMost = 254
)

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9]{4,128}$`)

// Driver describes Vandar.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "vandar", Fields: []gateway.Field{gwkit.Secret("api_key")},
			Min: 100, Currency: "IRT", PublicAddress: true,
			Page: 20 * time.Minute, MoneyBack: 22 * time.Minute,
			Docs: "https://docs.vandar.io/ipg_service/ipg/verify",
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

func (c *client) post(ctx context.Context, path string, in map[string]any) (gwkit.Res, int, error) {
	in["api_key"] = c.key
	res, err := c.conn.Do(ctx, http.MethodPost, api+path, gwkit.Req{JSON: in})
	if err != nil {
		return res, 0, err
	}
	status, ok := res.Body.Code("status")
	if !ok {
		return res, 0, c.conn.Unavailable("answer without a status")
	}
	return res, status, nil
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	rial, ok := gwkit.Rial(o.Toman)
	if !ok {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	if len(o.ReturnURL) > callbackMost {
		return gateway.Page{}, c.conn.Refused("callback_length", true, "")
	}
	res, status, err := c.post(ctx, "/send", map[string]any{
		"amount": rial, "callback_url": o.ReturnURL, "factorNumber": o.ID,
		"description": gwkit.Text(o.Description, 255),
	})
	if err != nil {
		return gateway.Page{}, err
	}
	token := gwkit.ID(res.Body.Str("token"), tokenRe)
	switch {
	case status == 1 && res.OK() && token != "":
		return gateway.Page{URL: start + token, Reference: token}, nil
	case status == 0 || res.Status >= 400:
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(res.Status), res.Status == http.StatusBadRequest, res.Body.Message())
	}
	return gateway.Page{}, c.conn.Unavailable("no token")
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	rial, ok := gwkit.Rial(gwkit.Asked(p))
	if !ok || gwkit.ID(p.Reference, tokenRe) == "" {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	res, status, err := c.post(ctx, "/transaction", map[string]any{"token": p.Reference})
	if err != nil {
		return gateway.Verdict{}, err
	}
	code, ok := res.Body.Code("code")
	if status != 1 || !ok {
		return gateway.Verdict{}, c.conn.Unavailable("no transaction code")
	}
	switch code {
	case 0:
		return gwkit.Waiting(), nil
	case 1:
		return c.verify(ctx, p, rial, res.Body)
	case 2:
		return result(p, rial, res.Body), nil
	case 3, 4:
		return gwkit.Closed(), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unknown transaction code")
}

// verify settles a transaction that waits for it; another amount is not
// verified, so Vandar gives the money back.
func (c *client) verify(ctx context.Context, p gateway.Opened, rial int64, seen gwkit.Obj) (gateway.Verdict, error) {
	if _, ok := seen.Int("amount"); ok && !covers(seen, rial) {
		v := gwkit.Held(gwkit.HeldAmount)
		v.Returned = true
		return v, nil
	}
	res, status, err := c.post(ctx, "/verify", map[string]any{"token": p.Reference})
	if err != nil {
		return gateway.Verdict{}, err
	}
	if status != 1 {
		return gateway.Verdict{}, c.conn.Unavailable("not verified")
	}
	return result(p, rial, res.Body), nil
}

// result reads a settled transaction.
func result(p gateway.Opened, rial int64, body gwkit.Obj) gateway.Verdict {
	switch factor := body.Text("factorNumber"); {
	case factor != "" && factor != p.Order.ID:
		return gwkit.Held(gwkit.HeldOrder)
	case !covers(body, rial):
		return gwkit.Held(gwkit.HeldAmount)
	}
	ref := body.Text("transId")
	if ref == "" {
		ref = p.Reference
	}
	return gwkit.Paid(ref)
}

func covers(body gwkit.Obj, rial int64) bool {
	amount, ok := body.Int("amount")
	if !ok {
		return false
	}
	wage, _ := body.Int("wage")
	return amount == rial || wage > 0 && amount == rial+wage
}
