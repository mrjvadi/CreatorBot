package rialit_test

import (
	"net/http/httptest"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/rialit"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": s}

const token = "TOK123"

func answer(body string) func(gwtest.Call) gwtest.Reply { return gwtest.Static(200, body) }

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, rialit.Driver(), cfg, gwtest.Reply{Body: `{"data":{"token":"` + token + `","amount":50000,"payer_amount":50500}}`})
	if err != nil || page.Asked != 50500 || page.URL != "https://pay.rialit.io/v1/"+token {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"amount":50000`, `"payer_id":4242`, `"order_id":"p7-1"`)
	if _, _, err := gwtest.Open(t, rialit.Driver(), cfg, gwtest.Reply{Body: `{"token":"` + token + `","payer_amount":100}`}); err == nil {
		t.Fatal("payer asked less")
	}
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, rialit.Driver(), cfg, gwtest.Opened(token), []gwtest.Case{
		{Name: "paid", Answer: answer(`{"data":{"status":"paid","order_id":"p7-1","amount":50000}}`), State: gateway.Paid},
		{Name: "amount", Answer: answer(`{"status":"paid","order_id":"p7-1","amount":500}`), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: answer(`{"status":"paid","order_id":"x","amount":50000}`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "bare paid", Answer: answer(`{"status":"paid"}`), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "unpaid", Answer: answer(`{"status":"pending"}`), State: gateway.Waiting},
		{Name: "expired", Answer: answer(`{"status":"expired"}`), State: gateway.Closed},
	})
}

func TestWebhook(t *testing.T) {
	g := gwtest.New(t, gwtest.Static(200, `{}`)).Gateway(t, rialit.Driver(), cfg).(gateway.Webhooks)
	body := []byte(`{"type":"payment.paid","event_id":"e1","data":{"id":"` + token + `"}}`)
	r := httptest.NewRequest("POST", "/h", nil)
	r.Header.Set("X-Rialit-Event", "payment.paid")
	r.Header.Set("X-Rialit-Delivery", "e1")
	_, ref, signed, v, err := g.Webhook(r, body)
	if err != nil || ref != token || signed || v.State != gateway.Unknown {
		t.Fatal(ref, signed, v, err)
	}
	r.Header.Set("X-Rialit-Delivery", "e2")
	if _, _, _, _, err := g.Webhook(r, body); err == nil {
		t.Fatal("mismatched headers taken")
	}
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, rialit.Driver(), cfg, gwtest.Order(), gwtest.Opened(token))
}
