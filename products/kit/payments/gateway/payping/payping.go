// Package payping drives PayPing's v3 API with the owner's token.
//
// Documents: https://docs.payping.ir/ is the official API reference, but it is
// a script-rendered page that could only be read in part (2026-12-27: POST
// /v3/pay/verify with paymentRefId and amount). The rest follows amo-bot (MIT),
// app/Modules/Payments/Drivers/PayPing, checked against public third-party
// integrations. Amounts are toman. Money not verified within 10 minutes goes
// back to the payer. api.payping.io serves servers outside Iran ("abroad").
// The reference verify needs comes with the payer's return; without one the
// payment's report is asked for it (the token then also needs read access).
package payping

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

const (
	live   = "https://api.payping.ir"
	abroad = "https://api.payping.io"
)

var (
	codeRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
	refRe  = regexp.MustCompile(`^[1-9]\d{0,17}$`)
)

// Driver describes PayPing.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "payping", Fields: []gateway.Field{gwkit.Secret("token"), gwkit.Switch("abroad")},
			Currency: "IRT", PublicAddress: true,
			Page: 20 * time.Minute, MoneyBack: 12 * time.Minute,
			Docs: "https://docs.payping.ir/",
		},
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			base := live
			if gwkit.On(c, "abroad") {
				base = abroad
			}
			return &client{token: c["token"], base: base, conn: conn}
		},
	}
}

type client struct {
	token, base string
	conn        *gwkit.Conn
}

func (c *client) do(ctx context.Context, method, path string, in any) (gwkit.Res, error) {
	return c.conn.Do(ctx, method, c.base+path, gwkit.Req{
		JSON: in, Keep5xx: true, Text: true,
		Header: map[string]string{"Authorization": "Bearer " + c.token},
	})
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	if o.Toman <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	res, err := c.do(ctx, http.MethodPost, "/v3/pay", map[string]any{
		"amount": o.Toman, "returnUrl": o.ReturnURL, "clientRefId": o.ID, "description": o.Description,
	})
	if err != nil {
		return gateway.Page{}, err
	}
	code := gwkit.ID(res.Body.Str("paymentCode"), codeRe)
	if res.Status != http.StatusOK || code == "" {
		return gateway.Page{}, c.refusal(res)
	}
	page := gateway.Page{URL: gwkit.PageURL(res.Body.Str("url"), "payping.ir", "payping.io"), Reference: code}
	if page.URL == "" {
		page.URL = c.base + "/v3/pay/start/" + code
	}
	// What its page asks when the payer is made to pay the fee.
	if asked, ok := res.Body.Int("gatewayAmount"); ok && asked > o.Toman {
		page.Asked = asked
	}
	return page, nil
}

// refusal reads why no payment was made.
func (c *client) refusal(res gwkit.Res) error {
	n, ok := res.Body.Obj("metaData").Int("code")
	if !ok || res.Status >= 500 {
		return c.conn.Unavailable("no payment code")
	}
	setup := n == 102 || n == 103 || n == 105 || n == 111 || n == 166 || n == 168
	return c.conn.Refused(strconv.FormatInt(n, 10), setup, res.Body.Message())
}

// Named is the paymentRefId in the "data" the return brings.
func (c *client) Named(r *http.Request) string {
	data := r.FormValue("data")
	if len(data) > 4096 {
		return ""
	}
	return gwkit.ID(gwkit.Parse([]byte(data)).Text("paymentRefId"), refRe)
}

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	if gwkit.ID(p.Reference, codeRe) == "" || p.Order.Toman <= 0 {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	refs := p.Named
	if len(refs) == 0 {
		refs = c.reported(ctx, p.Reference)
	}
	if len(refs) == 0 {
		return gwkit.Unasked(), nil
	}
	var failed error
	for _, ref := range refs {
		n, err := strconv.ParseInt(gwkit.ID(ref, refRe), 10, 64)
		if err != nil {
			continue
		}
		v, again, err := c.verify(ctx, p, n)
		if err != nil {
			failed = err
		}
		if !again && err == nil {
			return v, nil
		}
	}
	if failed != nil {
		return gateway.Verdict{}, failed
	}
	return gwkit.Waiting(), nil
}

// reported finds the references of paid tries in the payment's report.
func (c *client) reported(ctx context.Context, code string) []string {
	res, err := c.do(ctx, http.MethodGet, "/v3/report/"+code, nil)
	if err != nil || res.Status != http.StatusOK {
		return nil
	}
	var refs []string
	tries, _ := res.Body["tries"].([]any)
	for i := len(tries) - 1; i >= 0; i-- {
		t, _ := tries[i].(map[string]any)
		switch s, _ := gwkit.Obj(t).Int("status"); s {
		case 3, 5, 7, 8, 10:
			refs = append(refs, gwkit.Obj(t).Text("id"))
		}
	}
	if id := res.Body.Text("refId"); id != "" {
		refs = append(refs, id)
	}
	return refs
}

// verify asks about one reference; again means "not this one, not paid".
func (c *client) verify(ctx context.Context, p gateway.Opened, ref int64) (v gateway.Verdict, again bool, err error) {
	res, err := c.do(ctx, http.MethodPost, "/v3/pay/verify",
		map[string]any{"paymentRefId": ref, "paymentCode": p.Reference, "amount": p.Order.Toman})
	if err != nil {
		return v, false, err
	}
	return c.answer(p, ref, res)
}

// answer reads what verify said.
func (c *client) answer(p gateway.Opened, ref int64, res gwkit.Res) (v gateway.Verdict, again bool, err error) {
	meta := res.Body.Obj("metaData")
	code, _ := meta.Int("code")
	switch {
	case res.Status == http.StatusOK && named(res.Body):
		return confirm(p, ref, res.Body), false, nil
	case res.Status == http.StatusConflict && code == 110, res.Status >= 400 && res.Status < 500 && code == 123:
		return confirm(p, ref, meta.Obj("message")), false, nil
	case res.Status == http.StatusAccepted, res.Status == http.StatusBadGateway && res.Body != nil, code == 155:
		return gwkit.MoneyIn(), false, nil
	case code == 137:
		v = gwkit.Held(gwkit.HeldAmount)
		v.Returned = true
		return v, false, nil
	case code == 121 && res.Status >= 400 && res.Status < 500:
		return v, true, nil
	}
	return v, false, c.conn.Unavailable("unexpected answer " + strconv.Itoa(res.Status))
}

func named(b gwkit.Obj) bool {
	return b["amount"] != nil || b["paymentRefId"] != nil || b["clientRefId"] != nil || b["code"] != nil
}

func confirm(p gateway.Opened, ref int64, said gwkit.Obj) gateway.Verdict {
	code, order := said.Str("code"), said.Str("clientRefId")
	if code != "" && !strings.EqualFold(code, p.Reference) || order != "" && order != p.Order.ID {
		return gwkit.Held(gwkit.HeldOrder)
	}
	switch amount, ok := said.Int("amount"); {
	case !ok:
		return gwkit.Held(gwkit.HeldUnproven)
	case amount != p.Order.Toman && amount != gwkit.Asked(p):
		return gwkit.Held(gwkit.HeldAmount)
	}
	if n := said.Text("paymentRefId"); refRe.MatchString(n) {
		return gwkit.Paid(n)
	}
	return gwkit.Paid(strconv.FormatInt(ref, 10))
}
