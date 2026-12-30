package atlaspay_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/atlaspay"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": s}

func answer(body string) func(gwtest.Call) gwtest.Reply { return gwtest.Static(200, body) }

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, atlaspay.Driver(), cfg, gwtest.Reply{Body: `{"orderId":31,"customerStartLink":"https://t.me/atlas?start=x","totalAmountToman":50200,"paymentDeadlineAt":"2030-01-02T03:04:05Z"}`})
	if err != nil || page.Asked != 50200 || page.Reference != "31" || page.Expires.Year() != 2030 {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"baseAmountToman":50000`, `"merchantOrderRef":"p7-1"`)
}

func TestCheck(t *testing.T) {
	paid := func(more string) func(gwtest.Call) gwtest.Reply {
		return answer(`{"success":true,"status":"confirmed","paid":true,` + more + `}`)
	}
	o := gwtest.Opened("31")
	o.Asked = 50200
	gwtest.Check(t, atlaspay.Driver(), cfg, o, []gwtest.Case{
		{Name: "paid", Answer: paid(`"merchantOrderRef":"p7-1","totalAmountToman":50200`), State: gateway.Paid},
		{Name: "amount", Answer: paid(`"merchantOrderRef":"p7-1","totalAmountToman":50000`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: paid(`"merchantOrderRef":"x","totalAmountToman":50200`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "no order", Answer: paid(`"totalAmountToman":50200`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "short", Answer: paid(`"requiresManualDelivery":true`), State: gateway.Held, Reason: "pay.held.partial"},
		{Name: "unpaid", Answer: answer(`{"status":"awaiting_payment","paid":false}`), State: gateway.Waiting},
		{Name: "review", Answer: answer(`{"status":"admin_review"}`), State: gateway.Waiting, MoneyIn: true},
		{Name: "expired", Answer: answer(`{"status":"expired"}`), State: gateway.Closed},
		{Name: "unknown", Answer: answer(`{"status":"odd"}`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, atlaspay.Driver(), cfg, gwtest.Order(), gwtest.Opened("31"))
}
