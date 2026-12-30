package payping_test

import (
	"net/http/httptest"
	"net/url"
	"strings"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/payping"
)

const s = gwtest.Secret

var cfg = gateway.Config{"token": s}

const code = "abcd1234efgh"

func answer(status int, body string) func(gwtest.Call) gwtest.Reply {
	return gwtest.Static(status, body)
}

func TestOpenAndNamed(t *testing.T) {
	page, p, err := gwtest.Open(t, payping.Driver(), cfg, gwtest.Reply{Body: `{"paymentCode":"` + code + `","gatewayAmount":50500}`})
	if err != nil || page.Asked != 50500 || page.URL != "https://api.payping.ir/v3/pay/start/"+code {
		t.Fatalf("%+v %v", page, err)
	}
	if c := p.Calls()[0]; c.Header.Get("Authorization") != "Bearer "+s {
		t.Error("token not sent")
	}
	gwtest.Sent(t, p.Calls()[0], `"amount":50000`, `"clientRefId":"p7-1"`)
	abroad := gateway.Config{"token": s, "abroad": "true"}
	_, p, _ = gwtest.Open(t, payping.Driver(), abroad, gwtest.Reply{Body: `{"paymentCode":"` + code + `"}`})
	if p.Calls()[0].Host != "api.payping.io" {
		t.Fatal(p.Calls()[0].Host)
	}
	g := p.Gateway(t, payping.Driver(), cfg).(gateway.Returns)
	form := url.Values{"data": {`{"paymentRefId":123,"paymentCode":"` + code + `"}`}}
	r := httptest.NewRequest("POST", "/r", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if got := g.Named(r); got != "123" {
		t.Fatal(got)
	}
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, payping.Driver(), cfg, gwtest.Opened(code, "123"), []gwtest.Case{
		{Name: "paid", Answer: answer(200, `{"amount":50000,"paymentRefId":123,"code":"`+code+`","clientRefId":"p7-1"}`), State: gateway.Paid},
		{Name: "before", Answer: answer(409, `{"metaData":{"code":110,"message":{"amount":50000}}}`), State: gateway.Paid},
		{Name: "before no amount", Answer: answer(409, `{"metaData":{"code":110}}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "amount", Answer: answer(200, `{"amount":5000}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: answer(200, `{"amount":50000,"clientRefId":"x"}`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "other amount", Answer: answer(400, `{"metaData":{"code":137}}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "unpaid", Answer: answer(400, `{"metaData":{"code":121}}`), State: gateway.Waiting},
		{Name: "confirming", Answer: answer(202, `{}`), State: gateway.Waiting, MoneyIn: true},
		{Name: "another site", Answer: answer(200, `{"ok":true}`), Err: true},
		{Name: "report finds it", Change: func(o *gateway.Opened) { o.Named = nil }, State: gateway.Paid, Answer: func(c gwtest.Call) gwtest.Reply {
			if strings.HasPrefix(c.Path, "/v3/report/") {
				return gwtest.Reply{Body: `{"tries":[{"status":5,"id":123}]}`}
			}
			return gwtest.Reply{Body: `{"amount":50000}`}
		}},
		{Name: "no report", Change: func(o *gateway.Opened) { o.Named = nil }, State: gateway.Waiting, Answer: answer(403, `{}`)},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, payping.Driver(), cfg, gwtest.Order(), gwtest.Opened(code, "123"))
}
