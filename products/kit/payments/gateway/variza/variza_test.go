package variza_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strings"

	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwtest"
	"github.com/mrjvadi/products/kit/payments/gateway/variza"
)

const s = gwtest.Secret

var cfg = gateway.Config{"api_key": s, "webhook_secret": "hook-" + s}

const slug = "slug_123"

func TestOpen(t *testing.T) {
	page, p, err := gwtest.Open(t, variza.Driver(), cfg, gwtest.Reply{Status: 201, Body: `{"slug":"` + slug + `","pay_url":"https://variza.ir/p/1"}`})
	if err != nil || page.Reference != slug {
		t.Fatalf("%+v %v", page, err)
	}
	gwtest.Sent(t, p.Calls()[0], `"amount":50000`, `"expires_in":"30m"`)
	_, _, err = gwtest.Open(t, variza.Driver(), cfg, gwtest.Reply{Status: 422, Body: `{"message":"callback_url"}`})
	gwtest.Refused(t, err)
	if variza.Driver().Validate(gateway.Config{"api_key": "a", "webhook_secret": "b", "card": "12345"}) == nil {
		t.Fatal("card taken")
	}
}

func TestWebhook(t *testing.T) {
	p := gwtest.New(t, gwtest.Static(200, `{}`))
	g := p.Gateway(t, variza.Driver(), cfg)
	v, err := g.Check(context.Background(), gwtest.Opened(slug))
	if err != nil || v.State != gateway.Waiting || !v.Unasked || len(p.Calls()) != 0 {
		t.Fatal(v, err)
	}
	send := func(body, key string) (string, bool, gateway.Verdict, error) {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(body))
		r := httptest.NewRequest("POST", "/h", nil)
		r.Header.Set("X-Webhook-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		_, ref, signed, v, err := g.(gateway.Webhooks).Webhook(r, []byte(body))
		return ref, signed, v, err
	}
	paid := `{"event":"payment.paid","status":"paid","slug":"` + slug + `","amount":50004,"base_amount":50000}`
	ref, signed, v, err := send(paid, cfg["webhook_secret"])
	if err != nil || !signed || ref != slug || v.State != gateway.Paid || v.Toman != 50000 {
		t.Fatal(ref, signed, v, err)
	}
	_, _, v, _ = send(strings.Replace(paid, "50004", "49000", 1), cfg["webhook_secret"])
	if v.State != gateway.Held || v.Reason != "pay.held.amount" {
		t.Fatal(v)
	}
	if _, signed, v, err := send(paid, "forged"); err == nil || signed || v.State != gateway.Unknown {
		t.Fatal("forged webhook taken")
	}
	if _, _, v, err := send(`{"event":"other"}`, cfg["webhook_secret"]); err != nil || v.State != gateway.Unknown {
		t.Fatal(v, err)
	}
}
