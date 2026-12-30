// Package bluepal drives Bluepal with the owner's merchant id and API key.
//
// No official document could be reached on 2026-12-27 (https://bluepal.ir/docs
// is an empty page). The driver follows amo-bot (MIT),
// app/Modules/Payments/Drivers/Bluepal: POST payments/request (result 100),
// GET payments/verify/{track} (100 with status success, 201 verified before,
// 202 unpaid), toman. Bluepal knows no order id: the track id binds.
package bluepal

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const api = "https://bluepal.ir/api/v1"

var trackRe = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)

// Driver describes Bluepal.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "bluepal",
			Fields: []gateway.Field{
				{Name: "merchant_id", Required: true, Kind: "text", Max: 64},
				gwkit.Secret("api_key"),
			},
			Currency: "IRT", PublicAddress: true, Page: 15 * time.Minute,
			Docs: "https://bluepal.ir/docs", Unproven: true,
		},
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			return &client{merchant: c["merchant_id"], key: c["api_key"], conn: conn}
		},
	}
}

type client struct {
	merchant, key string
	conn          *gwkit.Conn
}

func (c *client) do(ctx context.Context, method, path string, in any) (gwkit.Res, int, error) {
	res, err := c.conn.Do(ctx, method, api+path, gwkit.Req{JSON: in, Header: map[string]string{"Authorization": "Bearer " + c.key}})
	if err != nil {
		return res, 0, err
	}
	code, ok := res.Body.Code("result")
	if !ok {
		return res, 0, c.conn.Unavailable("answer without a result")
	}
	return res, code, nil
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	res, code, err := c.do(ctx, http.MethodPost, "/payments/request", map[string]any{
		"merchant_id": c.merchant, "amount": o.Toman, "callback_url": o.ReturnURL,
		"description": gwkit.Text(o.Description, 255),
	})
	if err != nil {
		return gateway.Page{}, err
	}
	if !res.OK() || code != 100 {
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(code), false, res.Body.Message())
	}
	track := gwkit.ID(res.Body.Text("track_id"), trackRe)
	url := gwkit.PageURL(res.Body.Str("payment_url"), "bluepal.ir")
	if track == "" || url == "" {
		return gateway.Page{}, c.conn.Unavailable("no payment page")
	}
	return gateway.Page{URL: url, Reference: track}, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	if gwkit.ID(p.Reference, trackRe) == "" {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	res, code, err := c.do(ctx, http.MethodGet, "/payments/verify/"+p.Reference, nil)
	if err != nil {
		return gateway.Verdict{}, err
	}
	state := strings.ToLower(res.Body.Str("status"))
	switch {
	case code == 100 && state == "success" && res.OK(), code == 201:
		switch amount, ok := res.Body.Int("amount"); {
		case !ok:
			return gwkit.Held(gwkit.HeldUnproven), nil
		case amount != gwkit.Asked(p):
			return gwkit.Held(gwkit.HeldAmount), nil
		}
		return gwkit.Paid(p.Reference), nil
	case code == 202, code == 100 && state != "" && state != "success":
		return gwkit.Waiting(), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unexpected result")
}
