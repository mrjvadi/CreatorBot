package stars

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type rec struct {
	mu   sync.Mutex
	pre  []PreCheckout
	paid []Paid
}

func (r *rec) OnPreCheckout(_ context.Context, q PreCheckout) {
	r.mu.Lock()
	r.pre = append(r.pre, q)
	r.mu.Unlock()
}
func (r *rec) OnPaid(_ context.Context, p Paid) {
	r.mu.Lock()
	r.paid = append(r.paid, p)
	r.mu.Unlock()
}

func TestSnifferSeesPaymentsAndPassesBodyThrough(t *testing.T) {
	body := `{"ok":true,"result":[
	 {"update_id":1,"pre_checkout_query":{"id":"q1","from":{"id":42},"currency":"XTR","total_amount":100,"invoice_payload":"pay:7"}},
	 {"update_id":2,"message":{"message_id":9,"from":{"id":42},"chat":{"id":42,"type":"private"},"successful_payment":{"currency":"XTR","total_amount":100,"invoice_payload":"pay:7","telegram_payment_charge_id":"CH1"}}},
	 {"update_id":3,"message":{"message_id":10,"from":{"id":5},"chat":{"id":5,"type":"private"},"text":"hi"}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }))
	defer srv.Close()
	s := &Sniffer{}
	r := &rec{}
	s.SetSink(r)
	resp, err := (&http.Client{Transport: s}).Post(srv.URL+"/bot1:x/getUpdates", "application/json", strings.NewReader("{}"))
	if err == nil {
		defer resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	if string(got) != body {
		t.Fatal("body changed")
	}
	if len(r.pre) != 1 || r.pre[0].ID != "q1" || r.pre[0].FromID != 42 || r.pre[0].Payload != "pay:7" || r.pre[0].TotalAmount != 100 {
		t.Fatalf("pre %+v", r.pre)
	}
	if len(r.paid) != 1 || r.paid[0].ChargeID != "CH1" || r.paid[0].FromID != 42 {
		t.Fatalf("paid %+v", r.paid)
	}
	// other methods are never inspected
	r2 := &rec{}
	s.SetSink(r2)
	if resp2, err := (&http.Client{Transport: s}).Post(srv.URL+"/bot1:x/sendMessage", "application/json", strings.NewReader("{}")); err == nil {
		resp2.Body.Close()
	}
	if len(r2.pre)+len(r2.paid) != 0 {
		t.Fatal("sniffed a non-getUpdates call")
	}
}

func TestInvoiceShape(t *testing.T) {
	var got map[string]any
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	defer srv.Close()
	c := NewAPI("1:tok", srv.URL, nil)
	if err := c.SendInvoice(context.Background(), 42, "Gold", "30 days", "pay:7", 100); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, "/sendInvoice") || got["currency"] != "XTR" || got["provider_token"] != "" {
		t.Fatalf("%s %v", path, got)
	}
	prices := got["prices"].([]any)
	if len(prices) != 1 || prices[0].(map[string]any)["amount"].(float64) != 100 {
		t.Fatalf("prices %v", prices)
	}
	if err := c.RefundStarPayment(context.Background(), 42, "CH1"); err != nil || got["telegram_payment_charge_id"] != "CH1" {
		t.Fatalf("refund %v %v", err, got)
	}
	bad := NewAPI("1:SECRETTOKEN", "http://127.0.0.1:1", nil)
	if err := bad.AnswerPreCheckout(context.Background(), "q", true, ""); err == nil || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatalf("token leaked or no error: %v", err)
	}
}
