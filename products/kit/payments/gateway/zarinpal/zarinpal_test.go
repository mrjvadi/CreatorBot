package zarinpal_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/zarinpal"
)

const s = gwtest.Secret

var cfg = gateway.Config{"merchant_id": s}

const auth = "A00000000000000000000000000000000001"

func verify(body string) func(gwtest.Call) gwtest.Reply { return gwtest.Static(200, body) }

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, zarinpal.Driver(), cfg, gwtest.Reply{Body: `{"data":{"code":100,"authority":"` + auth + `"},"errors":[]}`})
	if err != nil || page.Reference != auth || page.URL != "https://payment.zarinpal.com/pg/StartPay/"+auth {
		t.Fatalf("%+v %v", page, err)
	}
	c := p.Calls()[0]
	if c.Host != "payment.zarinpal.com" {
		t.Error(c.Host)
	}
	gwtest.Sent(t, c, `"amount":500000`, `"currency":"IRR"`, `"order_id":"p7-1"`)
	_, _, err = gwtest.Open(t, zarinpal.Driver(), cfg, gwtest.Reply{Body: `{"data":[],"errors":{"code":-10,"message":"bad ` + s + `"}}`})
	gwtest.Refused(t, err)
}

func TestSandbox(t *testing.T) {
	c := gateway.Config{"merchant_id": s, "sandbox": "true"}
	_, p, err := gwtest.Open(t, zarinpal.Driver(), c, gwtest.Reply{Body: `{"data":{"code":100,"authority":"` + auth + `"}}`})
	if err != nil || p.Calls()[0].Host != "sandbox.zarinpal.com" || !zarinpal.Driver().TestMode(c) {
		t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, zarinpal.Driver(), cfg, gwtest.Opened(auth), []gwtest.Case{
		{Name: "paid", Answer: verify(`{"data":{"code":100,"ref_id":9}}`), State: gateway.Paid},
		{Name: "before", Answer: verify(`{"data":{"code":101,"ref_id":9}}`), State: gateway.Paid},
		{Name: "unpaid", Answer: verify(`{"data":[],"errors":{"code":-51}}`), State: gateway.Waiting},
		{Name: "amount", Answer: verify(`{"data":[],"errors":{"code":-50}}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "unknown code", Answer: verify(`{"data":[],"errors":{"code":-54}}`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, zarinpal.Driver(), cfg, gwtest.Order(), gwtest.Opened(auth))
}
