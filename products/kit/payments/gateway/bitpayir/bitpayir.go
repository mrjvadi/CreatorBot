// Package bitpayir drives BitPay.ir with the owner's API key.
//
// Documents: the official sample at https://charge.bitpay.ir/ (read 2026-12-27
// through a web search) shows only gateway-send and the page address;
// bitpay.ir/api-doc did not answer that day. The verify call
// (gateway-result-second with json=1: status 1 paid, 11 verified before, -4 not
// paid) follows amo-bot (MIT), app/Modules/Payments/Drivers/BitPayIr, whose
// amounts are rial (one third-party library says toman: the owner should try a
// small payment first). The test service is payment-test with BitPay's public
// demo key.
//
// BitPay needs the trans_id its return brings; until one came there is nothing
// to ask. factorId must be a number: a non-numeric order id is hashed.
package bitpayir

import (
	"context"
	"hash/fnv"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const (
	live = "https://bitpay.ir/payment"
	demo = "https://bitpay.ir/payment-test"
	// demoKey is the key BitPay publishes for its test service.
	demoKey = "adxcv-zzadq-polkjsad-opp13opoz-1sdf455aadzmck1244567"
)

var idRe = regexp.MustCompile(`^[1-9]\d{0,18}$`)

func test(c gateway.Config) bool { return gwkit.Value(c, "api_key") == demoKey }

// Driver describes BitPay.ir.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "bitpayir", Fields: []gateway.Field{gwkit.Secret("api_key")},
			// -2: at least 5,000 rial.
			Min: 500, Currency: "IRT", PublicAddress: true, Page: 20 * time.Minute,
			Docs: "https://charge.bitpay.ir/", Unproven: true,
		},
		Sandbox: test,
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			base := live
			if test(c) {
				base = demo
			}
			return &client{key: c["api_key"], base: base, conn: conn}
		},
	}
}

type client struct {
	key, base string
	conn      *gwkit.Conn
}

func (c *client) post(ctx context.Context, path string, form url.Values) (gwkit.Res, error) {
	form.Set("api", c.key)
	res, err := c.conn.Do(ctx, http.MethodPost, c.base+path, gwkit.Req{Form: form, Text: true})
	if err != nil {
		return res, err
	}
	// BitPay answers 200 always: anything else is another server's page.
	if res.Status != http.StatusOK {
		return res, c.conn.Unavailable("HTTP " + strconv.Itoa(res.Status))
	}
	return res, nil
}

// factor is the number BitPay knows the order by.
func factor(orderID string) string {
	if idRe.MatchString(orderID) {
		return orderID
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(orderID))
	return strconv.FormatUint(h.Sum64()>>1, 10)
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	rial, ok := gwkit.Rial(o.Toman)
	if !ok {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	res, err := c.post(ctx, "/gateway-send", url.Values{
		"amount": {strconv.FormatInt(rial, 10)}, "redirect": {o.ReturnURL},
		"factorId": {factor(o.ID)}, "description": {gwkit.Text(o.Description, 255)},
	})
	if err != nil {
		return gateway.Page{}, err
	}
	id := strings.TrimSpace(res.Text)
	if code, err := strconv.Atoi(id); err == nil && code < 0 {
		return gateway.Page{}, c.conn.Refused(id, code == -1 || code == -4, "")
	}
	if !idRe.MatchString(id) {
		return gateway.Page{}, c.conn.Unavailable("no payment id")
	}
	return gateway.Page{URL: c.base + "/gateway-" + id + "-get", Reference: id}, nil
}

// Named is the trans_id a return brought.
func (c *client) Named(r *http.Request) string {
	return gwkit.ID(r.FormValue("trans_id"), idRe)
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	rial, ok := gwkit.Rial(gwkit.Asked(p))
	if !ok || !idRe.MatchString(p.Reference) {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	if len(p.Named) == 0 {
		return gwkit.Unasked(), nil
	}
	held, asked := "", false
	var failed error
	for _, trans := range p.Named {
		if !idRe.MatchString(trans) {
			continue
		}
		asked = true
		v, err := c.verify(ctx, p, trans, rial)
		switch {
		case err != nil:
			failed = err
		case v.State == gateway.Paid:
			return v, nil
		case v.State == gateway.Held:
			held = v.Reason
		}
	}
	switch {
	case held != "":
		return gwkit.Held(held), nil
	case failed != nil:
		return gateway.Verdict{}, failed
	case !asked:
		return gwkit.Unasked(), nil
	}
	return gwkit.Waiting(), nil
}

func (c *client) verify(ctx context.Context, p gateway.Opened, trans string, rial int64) (gateway.Verdict, error) {
	res, err := c.post(ctx, "/gateway-result-second", url.Values{"trans_id": {trans}, "id_get": {p.Reference}, "json": {"1"}})
	if err != nil {
		return gateway.Verdict{}, err
	}
	switch code, _ := res.Body.Code("status"); code {
	case -4:
		return gwkit.Waiting(), nil
	case 1, 11:
		amount, ok := res.Body.Int("amount")
		f := res.Body.Text("factorId")
		switch {
		case f != factor(p.Order.ID):
			return gwkit.Held(gwkit.HeldOrder), nil
		case !ok || amount != rial:
			return gwkit.Held(gwkit.HeldAmount), nil
		}
		return gwkit.Paid(trans), nil
	}
	return gateway.Verdict{}, c.conn.Unavailable("unexpected status")
}
