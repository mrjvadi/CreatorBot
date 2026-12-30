package bitpayir_test

import (
	"net/http/httptest"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/bitpayir"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": s}

func answer(body string) func(gwtest.Call) gwtest.Reply { return gwtest.Static(200, body) }

func TestOpenAndNamed(t *testing.T) {
	page, p, err := gwtest.Open(t, bitpayir.Driver(), cfg, gwtest.Reply{Body: "12345"})
	if err != nil || page.Reference != "12345" || page.URL != "https://bitpay.ir/payment/gateway-12345-get" {
		t.Fatalf("%+v %v", page, err)
	}
	f := p.Calls()[0].Form()
	if f.Get("amount") != "500000" || f.Get("factorId") == "" || f.Get("api") != s {
		t.Fatal(f)
	}
	_, _, err = gwtest.Open(t, bitpayir.Driver(), cfg, gwtest.Reply{Body: "-4"})
	gwtest.Refused(t, err)
	g := p.Gateway(t, bitpayir.Driver(), cfg).(gateway.Returns)
	if got := g.Named(httptest.NewRequest("GET", "/r?trans_id=99&id_get=12345", nil)); got != "99" {
		t.Fatal(got)
	}
	if got := g.Named(httptest.NewRequest("GET", "/r?trans_id=9x", nil)); got != "" {
		t.Fatal(got)
	}
}

func TestCheck(t *testing.T) {
	// The stand-in keeps the factor number the driver sent for this order.
	_, p, _ := gwtest.Open(t, bitpayir.Driver(), cfg, gwtest.Reply{Body: "12345"})
	factor := p.Calls()[0].Form().Get("factorId")
	paid := func(status, amount, factor string) func(gwtest.Call) gwtest.Reply {
		return answer(`{"status":` + status + `,"amount":` + amount + `,"factorId":"` + factor + `"}`)
	}
	gwtest.Check(t, bitpayir.Driver(), cfg, gwtest.Opened("12345", "99"), []gwtest.Case{
		{Name: "paid", Answer: paid("1", "500000", factor), State: gateway.Paid},
		{Name: "before", Answer: paid("11", "500000", factor), State: gateway.Paid},
		{Name: "amount", Answer: paid("1", "50000", factor), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: paid("11", "500000", "8"), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "unpaid", Answer: answer(`{"status":-4}`), State: gateway.Waiting},
		{Name: "nothing back", Answer: answer(`{"status":1}`), Change: func(o *gateway.Opened) { o.Named = nil }, State: gateway.Waiting},
		{Name: "text", Answer: answer(`-1`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, bitpayir.Driver(), cfg, gwtest.Order(), gwtest.Opened("12345", "99"))
}
