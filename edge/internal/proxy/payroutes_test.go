package proxy_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/edge/internal/proxy"
)

func TestThePaymentRoutesAreAClosedList(t *testing.T) {
	const id = "AbCdEfGhIjKlMnOpQrStUvWx"
	cases := []struct {
		method, path string
		length       int64
		want         bool
	}{
		{"GET", "/pay/r/" + id + "?Status=OK&x=%2F", 0, true},
		{"POST", "/pay/r/" + id, 100, true},
		{"POST", "/pay/h/nowpayments/" + id, -1, true},
		{"POST", "/pay/h/zibal/" + id, proxy.MaxPayBody, true},
		{"POST", "/pay/deposit/" + id, 10, true},
		{"GET", "/pay/cb/42", 0, true},
		{"POST", "/pay/cb/42", 0, false},
		{"POST", "/pay/h/zibal/" + id, proxy.MaxPayBody + 1, false},
		{"GET", "/pay/h/zibal/" + id, 0, false},
		{"GET", "/pay/r/" + id, 5, false},
		{"HEAD", "/pay/r/" + id, 0, false},
		{"PUT", "/pay/r/" + id, 0, false},
		{"POST", "/pay/deposit/" + id + "/", 1, false},
		{"POST", "/pay/deposit/" + id + "x", 1, false},
		{"POST", "/pay/h/Zibal/" + id, 1, false},
		{"GET", "/pay/r/" + id[:23] + "%2F", 0, false},
		{"POST", "/pay/h/zibal%2F..%2Fadmin/" + id, 1, false},
		{"POST", "/pay%2Fdeposit%2F" + id, 1, false},
		{"GET", "/pay/cb/42?q=" + strings.Repeat("a", proxy.MaxPayQuery), 0, false},
		{"GET", "/pay/", 0, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "https://x.test"+c.path, nil)
		r.ContentLength = c.length
		if got := proxy.AllowedRequest(r); got != c.want {
			t.Errorf("%s %s (%d): %v", c.method, c.path, c.length, got)
		}
	}
}
