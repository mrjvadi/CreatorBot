package aban_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/aban"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": "ag_live_" + s, "webhook_secret": "hook-" + s}

const id = "inv_1234"

// stand answers the read and the verify.
func stand(get, verify gwtest.Reply) func(gwtest.Call) gwtest.Reply {
	return func(c gwtest.Call) gwtest.Reply {
		if c.Method == "POST" {
			return verify
		}
		return get
	}
}

func invoice(status string) gwtest.Reply {
	return gwtest.Reply{Body: `{"status":"` + status + `","order_id":"p7-1","amount_rial":500000}`}
}

func TestOpen(t *testing.T) {
	ok := `{"invoice_id":"` + id + `","status":"pending","amount_rial":500000,"payable_rial":500030,"payment_url":"https://abangateway.ir/p/1"}`
	page, p, err := gwtest.Open(t, aban.Driver(), cfg, gwtest.Reply{Status: 201, Body: ok})
	if err != nil || page.Asked != 50003 || page.Reference != id {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"amount_rial":500000`, `"order_id":"p7-1"`)
	_, _, err = gwtest.Open(t, aban.Driver(), cfg, gwtest.Reply{Status: 409, Body: `{"error":{"code":"no_card_registered"}}`})
	gwtest.Refused(t, err)
	if !aban.Driver().TestMode(gateway.Config{"api_key": "ag_test_x"}) || aban.Driver().TestMode(cfg) {
		t.Fatal("test mode")
	}
}

func TestCheck(t *testing.T) {
	ok := gwtest.Reply{Body: `{"verified":true,"order_id":"p7-1","amount_rial":500000}`}
	conflict := gwtest.Reply{Status: 409, Body: `{"error":{"code":"already_verified"}}`}
	gwtest.Check(t, aban.Driver(), cfg, gwtest.Opened(id), []gwtest.Case{
		{Name: "paid", Answer: stand(invoice("paid"), ok), State: gateway.Paid},
		{Name: "before", Answer: stand(invoice("paid"), conflict), State: gateway.Paid},
		{Name: "before no amount", Answer: stand(gwtest.Reply{Body: `{"status":"paid"}`}, conflict), State: gateway.Held, Reason: "pay.held.unproven"},
		{Name: "amount", Answer: stand(gwtest.Reply{Body: `{"status":"paid","order_id":"p7-1","amount_rial":50000}`}, ok), State: gateway.Held, Reason: "pay.held.amount"},
		{Name: "order", Answer: stand(invoice("paid"), gwtest.Reply{Body: `{"verified":true,"order_id":"x"}`}), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "unpaid", Answer: stand(invoice("pending"), ok), State: gateway.Waiting},
		{Name: "part", Answer: stand(invoice("partially_paid"), ok), State: gateway.Waiting, MoneyIn: true},
		{Name: "expired", Answer: stand(invoice("expired"), ok), State: gateway.Closed},
		{Name: "not yet", Answer: stand(invoice("paid"), gwtest.Reply{Status: 402, Body: `{"error":{"code":"not_yet_paid"}}`}), State: gateway.Waiting},
	})
}

func TestWebhookAndTest(t *testing.T) {
	p := gwtest.New(t, gwtest.Static(404, `{"error":{"code":"invoice_not_found"}}`))
	g := p.Gateway(t, aban.Driver(), cfg)
	body := []byte(`{"order_id":"p7-1","invoice_id":"` + id + `"}`)
	mac := hmac.New(sha256.New, []byte(cfg["webhook_secret"]))
	mac.Write(body)
	r := httptest.NewRequest("POST", "/h", nil)
	r.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
	order, ref, signed, _, err := g.(gateway.Webhooks).Webhook(r, body)
	if err != nil || order != "p7-1" || ref != id || signed {
		t.Fatal(order, ref, signed, err)
	}
	if _, _, _, _, err := g.(gateway.Webhooks).Webhook(r, append(body, ' ')); err == nil {
		t.Fatal("forged notice taken")
	}
	if err := g.(gateway.Tester).Test(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, aban.Driver(), cfg, gwtest.Order(), gwtest.Opened(id))
}
