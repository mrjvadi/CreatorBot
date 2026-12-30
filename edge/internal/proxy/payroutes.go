package proxy

import (
	"net/http"
	"regexp"
)

// The payment routes of a bot (products/kit/SPEC-PAYMENTS.md), as closed as the
// rest of the list: one path segment each, no sub-path, no trailing slash.
var (
	payReturn = regexp.MustCompile(`^/pay/r/[A-Za-z0-9_-]{24}$`)
	payOldRet = regexp.MustCompile(`^/pay/cb/[0-9]{1,19}$`)
	payNotice = regexp.MustCompile(`^/pay/(h/[a-z0-9]{2,20}|deposit)/[A-Za-z0-9_-]{24}$`)
)

// The most a gateway may send.
const (
	MaxPayBody  = 64 << 10
	MaxPayQuery = 2 << 10
)

const (
	// HeaderPayFrom marks an answer to a payment route as the bot's own, so
	// that an edge never takes the refusal of a proxy on the way for the bot's.
	HeaderPayFrom = "X-Edge-Upstream"
	// HeaderReceived says when the edge first got a call it sends later.
	HeaderReceived = "X-Edge-Received-At"
)

// IsPay reports whether r is on a payment route. The escaped path is matched.
func IsPay(r *http.Request) bool {
	path := r.URL.EscapedPath()
	return payReturn.MatchString(path) || payOldRet.MatchString(path) || payNotice.MatchString(path)
}

// IsPayReturn reports the routes a payer's browser comes back on.
func IsPayReturn(path string) bool { return payReturn.MatchString(path) || payOldRet.MatchString(path) }

// payAllowed is IsPay with the method and size each route takes. A body may
// come without a declared length: the reader is what limits it.
func payAllowed(r *http.Request) bool {
	path := r.URL.EscapedPath()
	if len(r.URL.RawQuery) > MaxPayQuery {
		return false
	}
	switch r.Method {
	case http.MethodGet:
		return r.ContentLength == 0 && IsPayReturn(path)
	case http.MethodPost:
		return r.ContentLength <= MaxPayBody && (payReturn.MatchString(path) || payNotice.MatchString(path))
	}
	return false
}
