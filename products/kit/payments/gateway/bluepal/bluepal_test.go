package bluepal_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/bluepal"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
)

const s = gwtest.Secret

var cfg = gateway.Config{"merchant_id": "shop1", "api_key": s}

const track = "TRACK123"

func answer(status int, body string) func(gwtest.Call) gwtest.Reply {
	return gwtest.Static(status, body)
}

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, bluepal.Driver(), cfg, gwtest.Reply{Body: `{"result":100,"track_id":"` + track + `","payment_url":"https://bluepal.ir/pay/1"}`})
	if err != nil || page.Reference != track {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"amount":50000`, `"merchant_id":"shop1"`)
	if _, _, err := gwtest.Open(t, bluepal.Driver(), cfg, gwtest.Reply{Body: `{"result":100,"track_id":"` + track + `","payment_url":"https://evil.example/x"}`}); err == nil {
		t.Fatal("foreign page taken")
	}
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, bluepal.Driver(), cfg, gwtest.Opened(track), []gwtest.Case{
		{Name: "paid", Answer: answer(200, `{"result":100,"status":"success","amount":50000}`), State: gateway.Paid},
		{Name: "before", Answer: answer(400, `{"result":201,"amount":50000}`), State: gateway.Paid},
		{Name: "before no amount", Answer: answer(200, `{"result":201}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "amount", Answer: answer(200, `{"result":100,"status":"success","amount":500000}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "unpaid", Answer: answer(200, `{"result":202}`), State: gateway.Waiting},
		{Name: "success under error", Answer: answer(400, `{"result":100,"status":"success","amount":50000}`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, bluepal.Driver(), cfg, gwtest.Order(), gwtest.Opened(track))
}
