package vandar_test

import (
	"strings"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/vandar"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": s}

const token = "abc123token"

func answers(transaction, verify string) func(gwtest.Call) gwtest.Reply {
	return func(c gwtest.Call) gwtest.Reply {
		if strings.HasSuffix(c.Path, "/verify") {
			return gwtest.Reply{Body: verify}
		}
		return gwtest.Reply{Body: transaction}
	}
}

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, vandar.Driver(), cfg, gwtest.Reply{Body: `{"status":1,"token":"` + token + `"}`})
	if err != nil || page.URL != "https://ipg.vandar.io/v4/"+token {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"amount":500000`, `"factorNumber":"p7-1"`)
	_, _, err = gwtest.Open(t, vandar.Driver(), cfg, gwtest.Reply{Status: 401, Body: `{"message":"` + s + `"}`})
	gwtest.Refused(t, err)
}

func TestCheck(t *testing.T) {
	waiting := `{"status":1,"code":1,"amount":"500000.00"}`
	done := `{"status":1,"amount":"500000","transId":5,"factorNumber":"p7-1"}`
	gwtest.Check(t, vandar.Driver(), cfg, gwtest.Opened(token), []gwtest.Case{
		{Name: "paid", Answer: answers(waiting, done), State: gateway.Paid},
		{Name: "fee on top", Answer: answers(`{"status":1,"code":1}`, `{"status":1,"amount":501000,"wage":1000}`), State: gateway.Paid},
		{Name: "before", Answer: answers(`{"status":1,"code":2,"amount":500000}`, ""), State: gateway.Paid},
		{Name: "before no amount", Answer: answers(`{"status":1,"code":2}`, ""), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "amount", Answer: answers(`{"status":1,"code":1,"amount":1000}`, done), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: answers(waiting, `{"status":1,"amount":500000,"factorNumber":"x"}`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "unpaid", Answer: answers(`{"status":1,"code":0}`, ""), State: gateway.Waiting},
		{Name: "expired", Answer: answers(`{"status":1,"code":3}`, ""), State: gateway.Closed},
		{Name: "not verified", Answer: answers(waiting, `{"status":0}`), Err: true},
	})
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, vandar.Driver(), cfg, gwtest.Order(), gwtest.Opened(token))
}
