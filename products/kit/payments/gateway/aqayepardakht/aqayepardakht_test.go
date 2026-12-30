package aqayepardakht_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/aqayepardakht"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
)

const s = gwtest.Secret

var cfg = gateway.Config{"pin": s}

const id = "TR12345"

func answer(status int, body string) func(gwtest.Call) gwtest.Reply {
	return gwtest.Static(status, body)
}

func TestOpen(t *testing.T) {
	ok := gwtest.Reply{Body: `{"status":"success","transid":"` + id + `"}`}
	page, p, err := gwtest.Open(t, aqayepardakht.Driver(), cfg, ok)
	if err != nil || page.URL != "https://panel.aqayepardakht.ir/startpay/"+id {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"amount":50000`, `"invoice_id":"p7-1"`)
	page, _, _ = gwtest.Open(t, aqayepardakht.Driver(), gateway.Config{"pin": "sandbox"}, ok)
	if page.URL != "https://panel.aqayepardakht.ir/startpay/sandbox/"+id {
		t.Fatal(page.URL)
	}
	_, _, err = gwtest.Open(t, aqayepardakht.Driver(), cfg, gwtest.Reply{Status: 422, Body: `{"status":"error","code":"-6"}`})
	gwtest.Refused(t, err)
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, aqayepardakht.Driver(), cfg, gwtest.Opened(id), []gwtest.Case{
		{Name: "paid", Answer: answer(200, `{"status":"success","code":"1"}`), State: gateway.Paid},
		{Name: "before", Answer: answer(422, `{"status":"error","code":"2"}`), State: gateway.Paid},
		{Name: "unpaid", Answer: answer(200, `{"status":"error","code":"0"}`), State: gateway.Waiting},
		{Name: "amount", Answer: answer(422, `{"status":"error","code":"-10"}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "another site", Answer: answer(200, `{"code":1}`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, aqayepardakht.Driver(), cfg, gwtest.Order(), gwtest.Opened(id))
}
