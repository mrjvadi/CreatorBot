// Package panelapi is the base of every product's panel API: the hub's signed
// identity is verified, the Telegram user is resolved to the product's own
// notion of an admin, and handlers get small helpers for JSON, ids, the
// embedded app and the status endpoint.
package panelapi

import (
	"context"
	"crypto/ed25519"
	"log/slog"
	"net/http"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

// Gate answers the two questions every request must pass: did the hub sign
// it for this instance (panelv1.Verify), and is that Telegram user an admin
// here (Resolve, the product's own rule). A is what Resolve returns, e.g. an
// admin with its permissions; handlers read it with From.
type Gate[A any] struct {
	Key      ed25519.PublicKey // nil: every request is refused
	Instance string
	Now      func() time.Time // nil: time.Now
	Log      *slog.Logger     // nil: slog.Default()
	Resolve  func(ctx context.Context, telegramID int64) (A, error)
	Next     http.Handler
}

type ctxKey struct{}

func (g Gate[A]) now() time.Time {
	if g.Now == nil {
		return time.Now()
	}
	return g.Now()
}

func (g Gate[A]) log() *slog.Logger {
	if g.Log == nil {
		return slog.Default()
	}
	return g.Log
}

// ServeHTTP refuses with 403 unless both questions pass, then calls Next with
// the resolved value in the request context.
func (g Gate[A]) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := panelv1.Verify(g.Key, r.Header.Get(panelv1.HeaderIdentity), g.Instance, g.now())
	if err != nil {
		g.log().Info("refused", "path", r.URL.Path, "err", err)
		Fail(w, http.StatusForbidden, "forbidden")
		return
	}
	a, err := g.Resolve(r.Context(), id.TelegramID)
	if err != nil {
		Fail(w, http.StatusForbidden, "you are not an admin of this bot")
		return
	}
	g.Next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, a)))
}

// From is the value the Gate resolved; the zero A outside a Gate.
func From[A any](r *http.Request) A {
	a, _ := r.Context().Value(ctxKey{}).(A)
	return a
}

// Require answers 403 and reports false unless allowed.
func Require(w http.ResponseWriter, allowed bool) bool {
	if !allowed {
		Fail(w, http.StatusForbidden, "you do not have permission for this")
	}
	return allowed
}

// With returns r carrying a, so a handler reads it with From. It is for a
// second way in that a product authenticates itself (an API token) before it
// hands the request to the same handlers.
func With[A any](r *http.Request, a A) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, a))
}
