package nextpay_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/nextpay"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": s}

const id = "0f2c1d9a-1111-2222-3333-444455556666"

func answer(body string) func(gwtest.Call) gwtest.Reply { return gwtest.Static(200, body) }

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, nextpay.Driver(), cfg, gwtest.Reply{Body: `{"code":-1,"trans_id":"` + id + `"}`})
	if err != nil || page.Reference != id {
		t.Fatalf("%+v %v", page, err)
	}
	f := p.Calls()[0].Form()
	if f.Get("amount") != "50000" || f.Get("currency") != "IRT" || f.Get("order_id") != "p7-1" || f.Get("api_key") != s {
		t.Fatal(f)
	}
	_, _, err = gwtest.Open(t, nextpay.Driver(), cfg, gwtest.Reply{Body: `{"code":-33}`})
	gwtest.Refused(t, err)
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, nextpay.Driver(), cfg, gwtest.Opened(id), []gwtest.Case{
		{Name: "paid", Answer: answer(`{"code":0,"amount":50000,"order_id":"p7-1"}`), State: gateway.Paid},
		{Name: "rial", Answer: answer(`{"code":0,"amount":500000}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "no amount", Answer: answer(`{"code":0}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "order", Answer: answer(`{"code":0,"amount":50000,"order_id":"x"}`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "unpaid", Answer: answer(`{"code":-1}`), State: gateway.Waiting},
		{Name: "bank", Answer: answer(`{"code":-3}`), State: gateway.Waiting, MoneyIn: true},
		{Name: "cancelled", Answer: answer(`{"code":-2}`), State: gateway.Closed},
		{Name: "other amount", Answer: answer(`{"code":-24}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "before", Answer: answer(`{"code":-25}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "failed status", Answer: gwtest.Static(400, `{"code":0,"amount":50000}`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, nextpay.Driver(), cfg, gwtest.Order(), gwtest.Opened(id))
}
