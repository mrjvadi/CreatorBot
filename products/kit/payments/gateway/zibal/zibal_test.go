package zibal_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/zibal"
)

const s = gwtest.Secret

var cfg = gateway.Config{"merchant": s}

func answer(body string) func(gwtest.Call) gwtest.Reply { return gwtest.Static(200, body) }

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, zibal.Driver(), cfg, gwtest.Reply{Body: `{"result":100,"trackId":77}`})
	if err != nil || page.Reference != "77" || page.URL != "https://gateway.zibal.ir/start/77" {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"amount":500000`, `"orderId":"p7-1"`)
	_, _, err = gwtest.Open(t, zibal.Driver(), cfg, gwtest.Reply{Body: `{"result":102,"message":"` + s + `"}`})
	gwtest.Refused(t, err)
}

func TestTestMerchant(t *testing.T) {
	c := gateway.Config{"merchant": s, "sandbox": "1"}
	_, p, _ := gwtest.Open(t, zibal.Driver(), c, gwtest.Reply{Body: `{"result":100,"trackId":7}`})
	gwtest.Sent(t, p.Calls()[0], `"merchant":"zibal"`)
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, zibal.Driver(), cfg, gwtest.Opened("77"), []gwtest.Case{
		{Name: "paid", Answer: answer(`{"result":100,"amount":500000,"orderId":"p7-1","refNumber":1}`), State: gateway.Paid},
		{Name: "before", Answer: answer(`{"result":201,"amount":500000}`), State: gateway.Paid},
		{Name: "before no amount", Answer: answer(`{"result":201}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "toman not rial", Answer: answer(`{"result":100,"amount":50000}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "other order", Answer: answer(`{"result":100,"amount":500000,"orderId":"p8-1"}`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "unpaid", Answer: answer(`{"result":202}`), State: gateway.Waiting},
		{Name: "unknown track", Answer: answer(`{"result":203}`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, zibal.Driver(), cfg, gwtest.Order(), gwtest.Opened("77"))
}
