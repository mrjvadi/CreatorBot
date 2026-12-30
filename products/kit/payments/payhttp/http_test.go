package payhttp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/gateway/drivers"
	"github.com/mrjvadi/products/kit/payments/payhttp"
)

type rig struct {
	b      *paytest.Bot
	public *httptest.Server
	admin  *httptest.Server
	allow  map[payhttp.Perm]bool
	logs   *bytes.Buffer
	seen   []payhttp.Change
}

func newRig(t *testing.T) *rig {
	t.Helper()
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	b := paytest.New(t).Bot("i1", paytest.Opts{Drivers: drivers.All(), PublicURL: "https://bot.example",
		Change: func(c *payments.Config) { c.Log = log }})
	r := &rig{b: b, logs: logs, allow: map[payhttp.Perm]bool{payhttp.View: true, payhttp.Review: true, payhttp.Manage: true}}
	pub, adm := http.NewServeMux(), http.NewServeMux()
	(&payhttp.Public{Engine: b.Engine, BotUser: "test_bot", Log: log}).Register(pub)
	(&payhttp.Admin{Engine: b.Engine, Log: log, PublicURL: "https://bot.example",
		Allow:   func(_ *http.Request, p payhttp.Perm) bool { return r.allow[p] },
		Actor:   func(*http.Request) int64 { return 900 },
		Changed: func(_ context.Context, _ int64, c payhttp.Change) { r.seen = append(r.seen, c) }}).Register(adm, "/api/pay")
	r.public, r.admin = httptest.NewServer(pub), httptest.NewServer(adm)
	t.Cleanup(r.public.Close)
	t.Cleanup(r.admin.Close)
	return r
}

func do(t *testing.T, method, u, body string, header map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, u, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func (r *rig) api(t *testing.T, method, path, body string) (int, string) {
	return do(t, method, r.admin.URL+"/api/pay"+path, body, nil)
}

func (r *rig) must(t *testing.T, method, path, body string) string {
	t.Helper()
	code, out := r.api(t, method, path, body)
	if code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, code, out)
	}
	if strings.Contains(out, ":null") && !strings.Contains(out, `"decided_at":null`) && !strings.Contains(out, `"card":null`) {
		t.Fatalf("%s %s has a null: %s", method, path, out)
	}
	return out
}

const card = "6037991234567893"

func TestThePanel(t *testing.T) {
	r := newRig(t)
	for _, path := range []string{"/payments", "/deposits", "/methods"} {
		out := r.must(t, "GET", path, "")
		if strings.Contains(out, "null") {
			t.Fatal(path, out)
		}
	}
	r.must(t, "PUT", "/methods/card", `{"enabled":true,"values":{"sms":"1","forapp_key":"fk-secret","rikhtam_key":"rk-secret"},"version":0}`)
	r.must(t, "PUT", "/methods/zarinpal", `{"values":{"merchant_id":"merchant-secret-000000000000000000"},"version":0}`)
	r.must(t, "POST", "/cards", `{"number":"`+card+`","holder":"h","enabled":true}`)
	out := r.must(t, "GET", "/methods", "")
	for _, secret := range []string{"fk-secret", "rk-secret", "merchant-secret", card} {
		if strings.Contains(out, secret) {
			t.Fatal("returned", secret)
		}
	}
	if !strings.Contains(out, `"603799******7893"`) || !strings.Contains(out, `"can_test":true`) ||
		!strings.Contains(out, "https://bot.example/pay/deposit/") || !strings.Contains(out, `"secrets_set":["forapp_key","rikhtam_key"]`) {
		t.Fatal(out)
	}
	r.must(t, "POST", "/methods/order", `{"kinds":["zarinpal","card"]}`)
	r.must(t, "PUT", "/methods/card/access", `{"user_id":5,"mode":"block","note":"x"}`)
	r.must(t, "GET", "/methods/card/access", "")
	r.must(t, "POST", "/methods/card/test", "")
	if code, _ := r.api(t, "PUT", "/methods/card", `{"version":0}`); code != http.StatusConflict {
		t.Fatal("stale", code)
	}
	if code, _ := r.api(t, "PUT", "/methods/card", `{"oops":1}`); code != http.StatusBadRequest {
		t.Fatal("unknown field", code)
	}
	if code, _ := r.api(t, "POST", "/cards", `{"number":"6037991234567890"}`); code != http.StatusBadRequest {
		t.Fatal("luhn", code)
	}
	// permissions
	r.allow = map[payhttp.Perm]bool{payhttp.View: true}
	for _, c := range [][3]string{{"PUT", "/methods/card", `{}`}, {"POST", "/cards", `{}`}, {"DELETE", "/cards/1", ""},
		{"POST", "/payments/1/approve", ""}, {"POST", "/deposits/1/attach", `{}`}, {"PUT", "/methods/card/access", `{}`}} {
		if code, _ := r.api(t, c[0], c[1], c[2]); code != http.StatusForbidden {
			t.Fatal(c, code)
		}
	}
	r.allow = nil
	if code, _ := r.api(t, "GET", "/payments", ""); code != http.StatusForbidden {
		t.Fatal(code)
	}
}

func TestTheDepositRouteAndReview(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.b.On(payments.FeatureSMS)
	r.b.Save(payments.MethodInput{Kind: payments.KindCard,
		Values: map[string]string{"sms": "1", "forapp_key": "fk", "rikhtam_key": "rk"}})
	r.b.Card(card, 0)
	m, err := r.b.Method(ctx, payments.KindCard)
	if err != nil {
		t.Fatal(err)
	}
	o := r.b.Order(1, 5000)
	got, err := r.b.Open(ctx, o.Ref(), 1, payments.KindCard)
	if err != nil {
		t.Fatal(err)
	}
	at := strconv.FormatInt(r.b.Clock.Now().UnixMilli(), 10)
	sms := `{"id":"s1","amount":` + strconv.FormatInt(got.Payment.Asked*10, 10) +
		`,"unit":"rial","is_deposit":true,"bank":"b","received_at_ms":` + at + `}`
	u := r.public.URL + "/pay/deposit/" + m.PublicID
	if code, _ := do(t, "POST", u, sms, map[string]string{"X-API-Key": "wrong"}); code != http.StatusForbidden {
		t.Fatal(code)
	}
	if code, _ := do(t, "POST", u, "key=wrong&uid=1", nil); code != http.StatusForbidden {
		t.Fatal(code)
	}
	if code, _ := do(t, "POST", r.public.URL+"/pay/deposit/nothing-here-000000000000", sms, map[string]string{"X-API-Key": "fk"}); code != http.StatusForbidden {
		t.Fatal(code)
	}
	if code, _ := do(t, "POST", u, strings.Repeat("a", payhttp.MaxBody+1), map[string]string{"X-API-Key": "fk"}); code != http.StatusRequestEntityTooLarge {
		t.Fatal(code)
	}
	if code, out := do(t, "POST", u, url.Values{"key": {"rk"}, "test": {"1"}}.Encode(), nil); code != http.StatusOK {
		t.Fatal(code, out)
	}
	if r.b.Times(o) != 0 {
		t.Fatal("paid early")
	}
	for range 3 {
		if code, out := do(t, "POST", u, sms, map[string]string{"X-API-Key": "fk"}); code != http.StatusOK {
			t.Fatal(code, out)
		}
	}
	if r.b.Times(o) != 1 {
		t.Fatal("delivered", r.b.Times(o))
	}
	// the owner attaches a Rikhtam deposit by the tracking code
	o2 := r.b.Order(2, 7000)
	p2, err := r.b.Open(ctx, o2.Ref(), 2, payments.KindCard)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"key": {"rk"}, "uid": {"u1"}, "amount": {"70000"}, "invoice": {p2.Payment.Code}}
	if code, out := do(t, "POST", u, form.Encode(), nil); code != http.StatusOK || r.b.Times(o2) != 1 {
		t.Fatal(code, out)
	}
	// the panel's lists and one decision
	o3 := r.b.Order(3, 5000)
	p3, err := r.b.Open(ctx, o3.Ref(), 3, payments.KindCard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.b.SubmitReceipt(ctx, p3.Payment.ID, 3, "file", "uniq", "photo"); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Payments []struct {
			ID   int64
			Code string
		}
	}
	if err := json.Unmarshal([]byte(r.must(t, "GET", "/payments?tab=review", "")), &list); err != nil || len(list.Payments) != 1 {
		t.Fatal(list, err)
	}
	r.must(t, "GET", "/payments?code="+list.Payments[0].Code, "")
	path := "/payments/" + strconv.FormatInt(p3.Payment.ID, 10)
	if out := r.must(t, "POST", path+"/approve", ""); !strings.Contains(out, `"changed":true`) {
		t.Fatal(out)
	}
	if out := r.must(t, "POST", path+"/approve", ""); !strings.Contains(out, `"changed":false`) {
		t.Fatal(out)
	}
	if code, _ := r.api(t, "POST", path+"/reject", ""); code != http.StatusConflict {
		t.Fatal(code)
	}
	r.must(t, "GET", path, "")
	r.must(t, "GET", "/deposits", "")
	for _, secret := range []string{"fk", "rk", card} {
		if strings.Contains(r.logs.String(), "="+secret) || strings.Contains(r.logs.String(), card) {
			t.Fatal("logged", secret)
		}
	}
}

func TestTheReturnAndWebhookRoutes(t *testing.T) {
	r := newRig(t)
	if code, _ := do(t, "GET", r.public.URL+"/pay/r/no-such-token?status=OK", "", nil); code != http.StatusNotFound {
		t.Fatal(code)
	}
	if code, _ := do(t, "POST", r.public.URL+"/pay/h/variza/nothing-here-000000000000", "{}", nil); code != http.StatusNotFound {
		t.Fatal(code)
	}
}
