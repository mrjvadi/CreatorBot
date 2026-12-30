// Package zibal drives Zibal's IPG API with the owner's merchant code.
//
// Document: help.zibal.ir/IPG/API could not be read on 2026-12-27 (the fetch
// was refused), so the source is Zibal's official SDK,
// https://github.com/zibalco/gateway-nodejs/blob/master/src/index.js (read
// 2026-12-27: /v1/request, /v1/verify, results 100, 102-106, 201, 202, 203),
// with the live probe of 2026-11-02 the uploader driver was built on. Amounts
// are rial. amo-bot asks /v1/inquiry too and opens the page through a page of
// the shop because Zibal checks the referrer; the SDK has no inquiry, so only
// verify is used here, and the order id and amount of its answer are held to.
//
// Partly ported from amo-bot (MIT), app/Modules/Payments/Drivers/Zibal.
package zibal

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
	base = "https://gateway.zibal.ir"
	// testMerchant is Zibal's public test account.
	testMerchant = "zibal"
)

var trackRe = regexp.MustCompile(`^[1-9]\d{0,17}$`)

func test(c gateway.Config) bool {
	return gwkit.On(c, "sandbox") || gwkit.Value(c, "merchant") == testMerchant
}

// Driver describes Zibal.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind:   "zibal",
			Fields: []gateway.Field{gwkit.Secret("merchant"), gwkit.Switch("sandbox")},
			// 105: at least 1,000 rial; 113: at most 4,000,000,000 rial.
			Min: 100, Max: 400_000_000, Currency: "IRT", PublicAddress: true, Page: 15 * time.Minute,
			Docs: "https://github.com/zibalco/gateway-nodejs",
		},
		Sandbox: test,
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			m := c["merchant"]
			if test(c) {
				m = testMerchant
			}
			return &client{merchant: m, conn: conn}
		},
	}
}

type client struct {
	merchant string
	conn     *gwkit.Conn
}

func (c *client) post(ctx context.Context, path string, in map[string]any) (gwkit.Obj, int, error) {
	in["merchant"] = c.merchant
	res, err := c.conn.Do(ctx, http.MethodPost, base+path, gwkit.Req{JSON: in})
	if err != nil {
		return nil, 0, err
	}
	code, ok := res.Body.Code("result")
	if !ok {
		return nil, 0, c.conn.Unavailable("answer without a result")
	}
	return res.Body, code, nil
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	rial, ok := gwkit.Rial(o.Toman)
	if !ok {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	body, code, err := c.post(ctx, "/v1/request", map[string]any{
		"amount": rial, "callbackUrl": o.ReturnURL, "orderId": o.ID, "description": o.Description,
	})
	if err != nil {
		return gateway.Page{}, err
	}
	if code != 100 {
		setup := code >= 102 && code <= 104 || code == 106 || code == 115
		return gateway.Page{}, c.conn.Refused(strconv.Itoa(code), setup, body.Message())
	}
	track := gwkit.ID(body.Text("trackId"), trackRe)
	if track == "" {
		return gateway.Page{}, c.conn.Unavailable("no track id")
	}
	return gateway.Page{URL: base + "/start/" + track, Reference: track}, nil
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	want, ok := gwkit.Rial(gwkit.Asked(p))
	id, err := strconv.ParseInt(p.Reference, 10, 64)
	if !ok || err != nil {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	body, code, err := c.post(ctx, "/v1/verify", map[string]any{"trackId": id})
	switch {
	case err != nil:
		return gateway.Verdict{}, err
	case code == 202:
		return gwkit.Waiting(), nil
	case code != 100 && code != 201:
		return gateway.Verdict{}, c.conn.Unavailable("unexpected result")
	}
	amount, ok := body.Int("amount")
	switch order := body.Text("orderId"); {
	case order != "" && order != p.Order.ID:
		return gwkit.Held(gwkit.HeldOrder), nil
	case !ok:
		return gwkit.Held(gwkit.HeldUnproven), nil
	case amount != want:
		return gwkit.Held(gwkit.HeldAmount), nil
	}
	ref := body.Text("refNumber")
	if ref == "" {
		ref = p.Reference
	}
	return gwkit.Paid(ref), nil
}
