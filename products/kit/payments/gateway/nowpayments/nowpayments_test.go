package nowpayments_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"net/http/httptest"
	"strings"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/nowpayments"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": s, "ipn_secret": "ipn-" + s}

func usdOrder() gateway.Order {
	o := gwtest.Order()
	o.Amount = "0.84"
	return o
}

func opened(named ...string) gateway.Opened {
	o := gwtest.Opened("555", named...)
	o.Order = usdOrder()
	o.Kept = map[string]string{"usd": "0.84"}
	return o
}

func TestOpen(t *testing.T) {
	p := gwtest.New(t, gwtest.Static(200, `{"id":"555","invoice_url":"https://nowpayments.io/payment/?iid=555"}`))
	page, err := p.Gateway(t, nowpayments.Driver(), cfg).Open(context.Background(), usdOrder())
	if err != nil || page.Reference != "555" || page.Kept["usd"] != "0.84" {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"price_amount":0.84`, `"price_currency":"usd"`, `"order_id":"p7-1"`)
	if _, err := p.Gateway(t, nowpayments.Driver(), cfg).Open(context.Background(), gwtest.Order()); err == nil {
		t.Fatal("opened without a dollar amount")
	}
}

// pays answers /payment/{id} from a table of "status paid extra".
func pays(table map[string]string) func(gwtest.Call) gwtest.Reply {
	return func(c gwtest.Call) gwtest.Reply {
		id := c.Path[strings.LastIndex(c.Path, "/")+1:]
		body, ok := table[id]
		if !ok {
			return gwtest.Reply{Status: 500}
		}
		return gwtest.Reply{Body: `{"payment_id":` + id + `,` + body + `}`}
	}
}

func pay(status, paid string, more ...string) string {
	fields := map[string]string{"invoice_id": "555", "order_id": `"p7-1"`, "price_amount": "0.84", "price_currency": `"usd"`,
		"payment_status": `"` + status + `"`, "pay_amount": "0.0001", "actually_paid": paid}
	for i := 0; i+1 < len(more); i += 2 {
		fields[more[i]] = more[i+1]
	}
	var out []string
	for k, v := range fields {
		out = append(out, `"`+k+`":`+v)
	}
	return strings.Join(out, ",")
}

func TestCheck(t *testing.T) {
	one := func(body string) func(gwtest.Call) gwtest.Reply { return pays(map[string]string{"1": body}) }
	gwtest.Check(t, nowpayments.Driver(), cfg, opened("1"), []gwtest.Case{
		{Name: "paid", Answer: one(pay("finished", "0.0001")), State: gateway.Paid},
		{Name: "paid short", Answer: one(pay("finished", "0.00009")), State: gateway.Held, Reason: "pay.held.partial"},
		{Name: "partial", Answer: one(pay("partially_paid", "0.00005")), State: gateway.Held, Reason: "pay.held.partial"},
		{Name: "amount", Answer: one(pay("finished", "0.0001", "price_amount", "0.5")), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: one(pay("finished", "0.0001", "order_id", `"x"`)), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "invoice", Answer: one(pay("finished", "0.0001", "invoice_id", "6")), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "repeated", Answer: one(pay("finished", "0.0001", "parent_payment_id", "9")), State: gateway.Held, Reason: "pay.held.repeated"},
		{Name: "waiting", Answer: one(pay("waiting", "0")), State: gateway.Waiting},
		{Name: "confirming", Answer: one(pay("confirming", "0.0001")), State: gateway.Waiting, MoneyIn: true},
		{Name: "expired empty", Answer: one(pay("expired", "0")), State: gateway.Waiting},
		{Name: "nothing heard", Change: func(o *gateway.Opened) { o.Named = nil }, Answer: one(""), State: gateway.Waiting},
		{Name: "second pays", Change: func(o *gateway.Opened) { o.Named = []string{"2", "1"} }, State: gateway.Paid,
			Answer: pays(map[string]string{"1": pay("finished", "0.0001"), "2": pay("partially_paid", "0.00001")})},
		{Name: "one unreadable, one paid", Change: func(o *gateway.Opened) { o.Named = []string{"3", "1"} }, State: gateway.Paid,
			Answer: one(pay("finished", "0.0001"))},
		{Name: "unreadable", Change: func(o *gateway.Opened) { o.Named = []string{"3"} }, Answer: one(""), Err: true},
	})
}

func TestWebhook(t *testing.T) {
	g := gwtest.New(t, gwtest.Static(200, `{}`)).Gateway(t, nowpayments.Driver(), cfg).(gateway.Webhooks)
	body := `{"payment_id":1,"order_id":"p7-1","fee":{"b":1.50,"a":"x&y"},"actually_paid":0.00010}`
	// Keys sorted at every level, numbers as written.
	signed := `{"actually_paid":0.00010,"fee":{"a":"x&y","b":1.50},"order_id":"p7-1","payment_id":1}`
	mac := hmac.New(sha512.New, []byte(cfg["ipn_secret"]))
	mac.Write([]byte(signed))
	r := httptest.NewRequest("POST", "/h", nil)
	r.Header.Set("x-nowpayments-sig", hex.EncodeToString(mac.Sum(nil)))
	order, ref, isSigned, _, err := g.Webhook(r, []byte(body))
	if err != nil || order != "p7-1" || ref != "1" || isSigned {
		t.Fatal(order, ref, err)
	}
	if _, _, _, _, err := g.Webhook(r, []byte(strings.Replace(body, `"payment_id":1`, `"payment_id":2`, 1))); err == nil {
		t.Fatal("forged notice taken")
	}
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, nowpayments.Driver(), cfg, usdOrder(), opened("1"))
}
