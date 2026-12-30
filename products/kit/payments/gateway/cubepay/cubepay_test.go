package cubepay_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/cubepay"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
)

const s = gwtest.Secret

var cfg = gateway.Config{"token": s}

const auth = "AUTH1234567"

func answer(status int, body string) func(gwtest.Call) gwtest.Reply {
	return gwtest.Static(status, body)
}

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, cubepay.Driver(), cfg, gwtest.Reply{Body: `{"success":true,"method":"card","authority":"` + auth + `","pay_amount_toman":50007,"pay_page_url":"https://cubevps.ir/p/1","expires_in_minutes":30}`})
	if err != nil || page.Asked != 50007 || page.Reference != auth || page.Expires.IsZero() {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"price_amount":50000`, `"order_id":"p7-1"`)
}

func TestCheck(t *testing.T) {
	o := gwtest.Opened(auth)
	o.Asked = 50007
	gwtest.Check(t, cubepay.Driver(), cfg, o, []gwtest.Case{
		{Name: "paid", Answer: answer(200, `{"success":true,"status":"verified","order_id":"p7-1","amount":500070}`), State: gateway.Paid},
		{Name: "base price", Answer: answer(200, `{"success":true,"status":"verified","order_id":"p7-1","amount":500000}`), State: gateway.Paid},
		{Name: "before no amount", Answer: answer(409, `{"status":"verified"}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "toman", Answer: answer(200, `{"success":true,"status":"verified","order_id":"p7-1","amount":50000}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: answer(200, `{"success":true,"status":"verified","order_id":"x","amount":500000}`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "unpaid", Answer: answer(402, `{"success":false,"status":"pending"}`), State: gateway.Waiting},
		{Name: "expired", Answer: answer(410, `{"success":false,"status":"expired"}`), State: gateway.Closed},
		{Name: "bare 410", Answer: answer(410, `{}`), Err: true},
	})
	gwtest.Check(t, cubepay.Driver(), cfg, gwtest.Opened(""), []gwtest.Case{
		{Name: "status paid", Answer: answer(200, `{"success":true,"status":"finished","order_id":"p7-1","amount":500000,"authority":"`+auth+`"}`), State: gateway.Paid},
		{Name: "status no amount", Answer: answer(200, `{"success":true,"status":"finished","order_id":"p7-1"}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "status waiting", Answer: answer(200, `{"success":true,"status":"choosing_method"}`), State: gateway.Waiting},
		{Name: "status not found", Answer: answer(404, `{"success":false}`), State: gateway.Waiting},
		{Name: "status expired", Answer: answer(200, `{"success":true,"status":"expired"}`), State: gateway.Closed},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, cubepay.Driver(), cfg, gwtest.Order(), gwtest.Opened(auth))
}
