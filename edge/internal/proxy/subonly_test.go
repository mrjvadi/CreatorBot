package proxy_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/edge/internal/proxy"
)

func TestOnlyTheListedRequestsPass(t *testing.T) {
	const token = "AbCdEfGhIjKlMnOpQrStUvWxYz012345"
	cases := []struct {
		method, path string
		length       int64
		want         bool
	}{
		{"GET", "/s/" + token, 0, true},
		{"HEAD", "/s/" + token + "/feed", 0, true},
		{"GET", "/s/" + token + "?format=clash", 0, true},
		{"POST", "/s/" + token, 0, false},
		{"GET", "/app/", 0, true},
		{"HEAD", "/app/open.html", 0, true},
		{"GET", "/app/open.js", 0, true},
		{"GET", "/app/assets/index-1a2b.js", 0, true},
		{"GET", "/app/assets/vazir.woff2", 0, true},
		{"GET", "/app", 0, false},
		{"GET", "/app/assets/.env", 0, false},
		{"GET", "/app/assets/a/b.js", 0, false},
		{"GET", "/app/assets/..%2F..%2Fapi%2Fadmins", 0, false},
		{"GET", "/app/assets/x.map", 0, false},
		{"GET", "/app/index.html", 0, false},
		{"GET", "/app/api/home", 0, true},
		{"GET", "/app/api/services/12/connect", 0, true},
		{"GET", "/app/api/orders?before=9", 0, true},
		{"GET", "/app/api/wallet", 0, true},
		{"GET", "/app/api/home", 3, false},
		{"GET", "/app/api/session", 0, false},
		{"GET", "/app/api/admins", 0, false},
		{"GET", "/app/api/services/abc", 0, false},
		{"GET", "/app/api/orders%2F5", 0, false},
		{"POST", "/app/api/session", 200, true},
		{"POST", "/app/api/orders", 200, true},
		{"POST", "/app/api/orders/5/pay", 20, true},
		{"POST", "/app/api/orders/5/cancel", 0, true},
		{"POST", "/app/api/trial", 0, true},
		{"POST", "/app/api/orders", 64<<10 + 1, false},
		{"POST", "/app/api/orders", -1, false},
		{"POST", "/app/api/payments/5/receipt", 5 << 20, true},
		{"POST", "/app/api/payments/5/receipt", 6<<20 + 1, false},
		{"POST", "/app/api/payments/5/receipt", -1, false},
		{"POST", "/app/api/payments/5/approve", 2, false},
		{"POST", "/app/api/home", 2, false},
		{"POST", "/app/", 0, false},
		{"PUT", "/app/api/orders", 2, false},
		{"DELETE", "/app/api/orders/5", 0, false},
		{"POST", "/api/v1/users/1/wallet", 2, false},
		{"GET", "/api/users", 0, false},
		{"GET", "/healthz", 0, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "https://x.example"+c.path, strings.NewReader(""))
		r.ContentLength = c.length
		if got := proxy.AllowedRequest(r); got != c.want {
			t.Errorf("%s %s (%d): %v", c.method, c.path, c.length, got)
		}
	}
	upload := httptest.NewRequest(http.MethodPost, "/app/api/payments/1/receipt", nil)
	if !proxy.IsUpload(upload) || proxy.IsUpload(httptest.NewRequest(http.MethodPost, "/app/api/trial", nil)) {
		t.Error("upload")
	}
}
