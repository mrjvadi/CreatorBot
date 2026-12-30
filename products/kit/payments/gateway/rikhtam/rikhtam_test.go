package rikhtam_test

import (
	"context"
	"net/http/httptest"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/rikhtam"
)

const s = gwtest.Secret

var cfg = gateway.Config{"key": s}

func answer(body string) func(gwtest.Call) gwtest.Reply { return gwtest.Static(200, body) }

func TestOpenAndTest(t *testing.T) {
	page, p, err := gwtest.Open(t, rikhtam.Driver(), cfg, gwtest.Reply{Body: `{"ok":true,"invoice_id":"inv9","pay_url":"https://rikhtam.com/pay/inv9"}`})
	if err != nil || page.Reference != "inv9" {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"a":"crypto_create"`, `"amount":50000`, `"currency":"IRT"`)
	ok := gwtest.New(t, answer(`{"ok":true}`)).Gateway(t, rikhtam.Driver(), cfg).(gateway.Tester)
	if err := ok.Test(context.Background()); err != nil {
		t.Fatal(err)
	}
	bad := gwtest.New(t, gwtest.Static(403, `{"error":"bad_key"}`)).Gateway(t, rikhtam.Driver(), cfg).(gateway.Tester)
	gwtest.Refused(t, bad.Test(context.Background()))
}

func TestCheck(t *testing.T) {
	gwtest.Check(t, rikhtam.Driver(), cfg, gwtest.Opened("inv9"), []gwtest.Case{
		{Name: "paid", Answer: answer(`{"ok":true,"status":"paid","order_id":"p7-1"}`), State: gateway.Paid},
		{Name: "order", Answer: answer(`{"ok":true,"status":"paid","order_id":"x"}`), State: gateway.Held, Reason: "pay.held.order"},
		{Name: "unpaid", Answer: answer(`{"ok":true,"status":"wait"}`), State: gateway.Waiting},
		{Name: "canceled", Answer: answer(`{"ok":true,"status":"canceled"}`), State: gateway.Closed},
		{Name: "not ok", Answer: answer(`{"ok":false,"status":"paid"}`), Err: true},
	})
}

func TestWebhook(t *testing.T) {
	g := gwtest.New(t, answer(`{}`)).Gateway(t, rikhtam.Driver(), cfg).(gateway.Webhooks)
	r := httptest.NewRequest("POST", "/h", nil)
	for _, body := range []string{
		`{"event":"crypto.paid","key":"` + s + `","order_id":"p7-1","invoice_id":"inv9"}`,
		"event=crypto.paid&key=" + s + "&order_id=p7-1&invoice_id=inv9",
	} {
		order, ref, signed, _, err := g.Webhook(r, []byte(body))
		if err != nil || order != "p7-1" || ref != "inv9" || signed {
			t.Fatal(order, ref, signed, err)
		}
	}
	if _, _, _, _, err := g.Webhook(r, []byte(`{"key":"wrong","order_id":"p7-1"}`)); err == nil {
		t.Fatal("wrong key taken")
	}
}

func TestFaults(t *testing.T) {
	gwtest.Faults(t, rikhtam.Driver(), cfg, gwtest.Order(), gwtest.Opened("inv9"))
}
