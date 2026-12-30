// Package aqayepardakht drives AqayePardakht's API v2 with the owner's pin.
//
// Document (official, read 2026-12-27): https://aqayepardakht.ir/api/ (create,
// verify, codes 0, 1, 2 "verified before", -6 wrong pin, -10 other amount, -15
// wrong domain; toman, 1,000 to 400,000,000; the pin "sandbox" is the sandbox).
// verify takes the amount and refuses another one, so 2 is paid.
//
// Partly ported from amo-bot (MIT), app/Modules/Payments/Drivers/AqayePardakht.
package aqayepardakht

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
	api        = "https://panel.aqayepardakht.ir/api/v2"
	start      = "https://panel.aqayepardakht.ir/startpay/"
	sandboxPin = "sandbox"
)

var transRe = regexp.MustCompile(`^[A-Za-z0-9]{3,64}$`)

func test(c gateway.Config) bool { return gwkit.Value(c, "pin") == sandboxPin }

// Driver describes AqayePardakht.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "aqayepardakht", Fields: []gateway.Field{gwkit.Secret("pin")},
			Min: 1000, Max: 400_000_000, Currency: "IRT", PublicAddress: true, Page: 20 * time.Minute,
			Docs: "https://aqayepardakht.ir/api/",
		},
		Sandbox: test,
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			return &client{pin: c["pin"], sandbox: test(c), conn: conn}
		},
	}
}

type client struct {
	pin     string
	sandbox bool
	conn    *gwkit.Conn
}

// post reads an answer; its errors come under status 422 too.
func (c *client) post(ctx context.Context, path string, in map[string]any) (gwkit.Obj, int, error) {
	in["pin"] = c.pin
	res, err := c.conn.Do(ctx, http.MethodPost, api+path, gwkit.Req{JSON: in})
	if err != nil {
		return nil, 0, err
	}
	status := res.Body.Str("status")
	if status != "success" && status != "error" {
		return nil, 0, c.conn.Unavailable("answer without a status")
	}
	code, ok := res.Body.Code("code")
	if status == "error" && !ok {
		return nil, 0, c.conn.Unavailable("error without a code")
	}
	return res.Body, code, nil
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	body, code, err := c.post(ctx, "/create", map[string]any{
		"amount": o.Toman, "callback": o.ReturnURL, "callback_method": "GET",
		"invoice_id": o.ID, "description": gwkit.Text(o.Description, 255),
	})
	if err != nil {
		return gateway.Page{}, err
	}
	if body.Str("status") != "success" {
		abs := code
		if abs < 0 {
			abs = -abs
		}
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(code), abs == 6 || abs == 14 || abs == 15, body.Message())
	}
	id := gwkit.ID(body.Str("transid"), transRe)
	if id == "" {
		return gateway.Page{}, c.conn.Unavailable("no transaction id")
	}
	url := start + id
	if c.sandbox {
		url = start + "sandbox/" + id
	}
	return gateway.Page{URL: url, Reference: id}, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	want := gwkit.Asked(p)
	if gwkit.ID(p.Reference, transRe) == "" || want <= 0 {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	body, code, err := c.post(ctx, "/verify", map[string]any{"amount": want, "transid": p.Reference})
	if err != nil {
		return gateway.Verdict{}, err
	}
	success := body.Str("status") == "success"
	switch {
	case (code == 1 || code == 2) && (success || code == 2):
		return gwkit.Paid(p.Reference), nil
	case code == 0:
		return gwkit.Waiting(), nil
	case code == -10 || code == 10:
		return gwkit.Held(gwkit.HeldAmount), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unexpected code " + strconv.Itoa(code))
}
