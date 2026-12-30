package proxy

import (
	"net/http"
	"regexp"
	"strings"
)

// The edge server exists for the VPN bot's customers and nothing else, so this
// list is closed: the subscription page, its feed and its logo
// (products/vpn/internal/subpage) and the customer web app
// (products/vpn/internal/webapp). The payment routes are in payroutes.go. A new public route of a product is not served
// until it is added here; an admin route never is.
var (
	subscriptionPath = regexp.MustCompile(`^/s/[A-Za-z0-9_-]{16,64}(/feed|/logo)?$`)
	appFile          = regexp.MustCompile(`^/app/(open\.html|open\.js|assets/[A-Za-z0-9_-][A-Za-z0-9._-]{0,127}` +
		`\.(js|css|woff2|woff|ttf|svg|png|jpg|webp|ico|json))?$`)
	appRead  = regexp.MustCompile(`^/app/api/(home|catalog|wallet|services|services/[0-9]{1,19}(/connect)?|orders|orders/[0-9]{1,19})$`)
	appWrite = regexp.MustCompile(`^/app/api/(session|trial|orders|orders/[0-9]{1,19}/(code|pay|cancel))$`)
	receipt  = regexp.MustCompile(`^/app/api/payments/[0-9]{1,19}/receipt$`)
)

// The most a customer may send.
const (
	maxForm    = 64 << 10
	maxReceipt = 6 << 20
)

// AllowedRequest reports whether r is one of the listed ones: reading with no
// body, or posting to the web app with a declared body within its limit. The
// escaped path is matched, so an encoded slash or dot cannot name another route.
func AllowedRequest(r *http.Request) bool {
	if IsPay(r) {
		return payAllowed(r)
	}
	path := r.URL.EscapedPath()
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return r.ContentLength == 0 &&
			(subscriptionPath.MatchString(path) || appFile.MatchString(path) || appRead.MatchString(path))
	case http.MethodPost:
		// A body of unknown length (-1) is refused.
		switch {
		case r.ContentLength < 0:
			return false
		case appWrite.MatchString(path):
			return r.ContentLength <= maxForm
		}
		return IsUpload(r) && r.ContentLength <= maxReceipt
	}
	return false
}

// IsUpload reports the one request that carries a file, which a server with a
// short read timeout gives longer.
func IsUpload(r *http.Request) bool {
	return r.Method == http.MethodPost && receipt.MatchString(r.URL.EscapedPath())
}

// scrub removes from a product's answer whatever could tell a customer where
// it runs: server banners and any redirect to the upstream itself.
func scrub(res *http.Response) error {
	for _, k := range []string{"Server", "Via", "X-Powered-By"} {
		res.Header.Del(k)
	}
	if t, ok := res.Request.Context().Value(ctxKey{}).(target); ok && strings.Contains(res.Header.Get("Location"), t.url.Host) {
		res.Header.Del("Location")
	}
	return nil
}

// RedirectToHTTPS sends a plain request to https. No port: the public one is
// 443 whatever the container listens on.
func RedirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	host := NormalizeHost(r.Host)
	if host == "" {
		Plain(w, http.StatusBadRequest, "Bad Request")
		return
	}
	if strings.Contains(host, ":") { // a bare IPv6 literal
		host = "[" + host + "]"
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
}
