package payhttp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/payments"
)

// Perm is what a panel route needs.
type Perm int

// The three permissions: a product maps them onto its own admin columns (as
// can_payments and can_settings).
const (
	View   Perm = iota // read payments and settings
	Review             // decide payments and deposits
	Manage             // change methods, cards and lists
)

// Admin is the panel's side. The product mounts it behind its panel gate.
type Admin struct {
	Engine *payments.Engine
	// Allow reports whether the caller has a permission. Required.
	Allow func(r *http.Request, p Perm) bool
	// Actor is the caller's Telegram id. Required.
	Actor func(r *http.Request) int64
	// Text reads a catalogue key in the caller's language.
	Text      func(ctx context.Context, key string) string
	PublicURL string
	// Switches reports the three feature switches, for the page to say why.
	Switches func(ctx context.Context) map[string]bool
	// Changed is told about every change the panel made. Optional.
	Changed func(ctx context.Context, actor int64, c Change)
	Log     *slog.Logger
}

func (a *Admin) text(ctx context.Context, key string) string {
	if a.Text == nil {
		return key
	}
	return a.Text(ctx, key)
}

// Register adds the routes under prefix (API.md), e.g. "/api/pay".
func (a *Admin) Register(mux *http.ServeMux, prefix string) {
	if a.Log == nil {
		a.Log = slog.Default()
	}
	route := func(pattern string, p Perm, h http.HandlerFunc) {
		method, path, _ := cutPattern(pattern)
		mux.HandleFunc(method+" "+prefix+path, func(w http.ResponseWriter, r *http.Request) {
			if panelapi.Require(w, a.Allow(r, p)) {
				h(w, r)
			}
		})
	}
	route("GET /methods", View, a.methods)
	route("PUT /methods/{kind}", Manage, a.saveMethod)
	route("POST /methods/order", Manage, a.order)
	route("POST /methods/{kind}/test", Manage, a.test)
	route("GET /methods/{kind}/access", View, a.access)
	route("PUT /methods/{kind}/access", Manage, a.setAccess)
	route("POST /cards", Manage, a.addCard)
	route("PUT /cards/{id}", Manage, a.saveCard)
	route("DELETE /cards/{id}", Manage, a.removeCard)
	route("POST /cards/order", Manage, a.orderCards)
	route("GET /payments", View, a.payments)
	route("GET /payments/{id}", View, a.payment)
	route("POST /payments/{id}/approve", Review, a.approve)
	route("POST /payments/{id}/reject", Review, a.reject)
	route("POST /payments/{id}/ask", Review, a.ask)
	route("GET /deposits", View, a.deposits)
	route("POST /deposits/{id}/attach", Review, a.attach)
}

func cutPattern(p string) (string, string, bool) {
	for i := range p {
		if p[i] == ' ' {
			return p[:i], p[i+1:], true
		}
	}
	return "", p, false
}

// fail maps an engine error to a status and {"error","code"}.
func (a *Admin) fail(w http.ResponseWriter, r *http.Request, err error) {
	code, status := "", 0
	switch {
	case errors.Is(err, payments.ErrNotFound):
		code, status = "not_found", http.StatusNotFound
	case errors.Is(err, payments.ErrInvalid):
		code, status = "invalid", http.StatusBadRequest
	case errors.Is(err, payments.ErrState), errors.Is(err, payments.ErrDecided):
		code, status = "state", http.StatusConflict
	case errors.Is(err, payments.ErrDuplicate):
		code, status = "duplicate", http.StatusConflict
	case errors.Is(err, payments.ErrBusy):
		code, status = "busy", http.StatusConflict
	default:
		a.Log.Error("payments: panel", "path", r.URL.Path, "err", err)
		panelapi.Reply(w, http.StatusInternalServerError, map[string]string{"error": "internal", "code": "internal"})
		return
	}
	msg := a.text(r.Context(), "pay.error."+code)
	if code == "invalid" {
		msg = err.Error()
	}
	panelapi.Reply(w, status, map[string]string{"error": msg, "code": code})
}

func queryInt(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return n
}

func ok(w http.ResponseWriter) { panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true}) }
