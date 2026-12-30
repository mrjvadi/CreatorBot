package hub

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

// Some platform services have their pages in this app and trust the identity
// the hub signs for a platform admin. Each checks its own admin list again.

// signedService is one request's destination on such a service.
type signedService struct {
	name     string // for the log
	target   *url.URL
	instance string // the signed audience; no rented bot can have this id
	path     string // on the service
	prefix   string // of the hub, told to the service
	down     string // what the operator reads when it cannot be reached
}

// operatorOnly runs fn for a platform admin; a write must come from this site.
func (h *Hub) operatorOnly(fn func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := h.user(r)
		switch {
		case id == 0:
			fail(w, http.StatusUnauthorized, "login required")
		case !h.isOperator(r, id):
			fail(w, http.StatusForbidden, "not a platform admin")
		case r.Method != http.MethodGet && r.Method != http.MethodHead && !h.sameOrigin(r):
			fail(w, http.StatusForbidden, "forbidden")
		default:
			fn(w, r, id)
		}
	}
}

func (h *Hub) serviceToken(instance string, operator int64) (string, error) {
	now := h.now()
	return panelv1.Sign(h.cfg.Key, panelv1.Identity{
		Instance: instance, TelegramID: operator, IssuedAt: now, ExpiresAt: now.Add(panelv1.TokenTTL),
	})
}

// proxySigned forwards r to the service as operator. The browser's cookies and
// its own x-panel-* headers never reach the service, and the service cannot
// set a cookie on this site.
func (h *Hub) proxySigned(w http.ResponseWriter, r *http.Request, operator int64, s signedService) {
	token, err := h.serviceToken(s.instance, operator)
	if err != nil {
		h.log.Error("sign identity", "err", err)
		fail(w, http.StatusInternalServerError, "could not sign")
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(s.target)
			pr.Out.URL.Path = s.path
			pr.Out.URL.RawPath = ""
			pr.Out.Host = s.target.Host
			for name := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(name), "x-panel-") {
					pr.Out.Header.Del(name)
				}
			}
			pr.Out.Header.Set(panelv1.HeaderIdentity, token)
			pr.Out.Header.Set(panelv1.HeaderPrefix, s.prefix)
			pr.Out.Header.Del("Cookie")
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			h.log.Warn("proxy platform service", "service", s.name, "err", err)
			if errors.Is(err, context.DeadlineExceeded) {
				fail(w, http.StatusGatewayTimeout, "the service took too long to answer")
				return
			}
			fail(w, http.StatusBadGateway, s.down)
		},
	}
	rp.ServeHTTP(w, r)
}

// within is r bounded by d.
func within(r *http.Request, d time.Duration) (*http.Request, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), d)
	return r.WithContext(ctx), cancel
}
