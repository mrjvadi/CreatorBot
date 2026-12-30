// Package payhttp is the web side of kit/payments: the public routes a
// payer's browser, a gateway and a phone app call, and the panel's routes.
package payhttp

import (
	"context"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/bankfeed"
	"github.com/mrjvadi/products/kit/ratelimit"
)

// MaxBody is the largest body a public route reads.
const MaxBody = 64 << 10

// Public serves /pay/r, /pay/h and /pay/deposit.
type Public struct {
	Engine  *payments.Engine
	BotUser string // @username without the @
	// Text reads a catalogue key in the request's language.
	Text func(ctx context.Context, key string) string
	Log  *slog.Logger

	limit *ratelimit.Limiter
}

// Register mounts the routes on the bot's public mux.
func (p *Public) Register(mux *http.ServeMux) {
	if p.Log == nil {
		p.Log = slog.Default()
	}
	p.limit = ratelimit.New(2, 30, 10_000, time.Now)
	mux.HandleFunc("GET /pay/r/{token}", p.limited(p.back))
	mux.HandleFunc("POST /pay/r/{token}", p.limited(p.back))
	mux.HandleFunc("POST /pay/h/{kind}/{id}", p.limited(p.hook))
	mux.HandleFunc("POST /pay/deposit/{id}", p.limited(p.deposit))
}

func (p *Public) limited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !p.limit.Allow(ratelimit.ClientIP(r)) {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable) // send it again; a 4xx would mean never
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxBody)
		next(w, r)
	}
}

const pageHTML = `<!doctype html><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}}</title>
<body dir="auto" style="font-family:system-ui,sans-serif;max-width:22rem;margin:4rem auto;padding:0 1rem;text-align:center">
<h1 style="font-size:1.25rem">{{.Title}}</h1><p>{{.Line}}</p>{{if .Bot}}<p><a href="{{.Bot}}">{{.Back}}</a></p>{{end}}`

func page() *template.Template { return template.Must(template.New("pay").Parse(pageHTML)) }

// back is the payer's browser returning: it only makes the bot ask.
func (p *Public) back(w http.ResponseWriter, r *http.Request) {
	got, err := p.Engine.Return(r.Context(), r.PathValue("token"), r)
	if errors.Is(err, payments.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	code := http.StatusOK
	if err != nil {
		p.Log.Warn("payments: return", "err", err)
		code = http.StatusServiceUnavailable // not stored: the edge sends it again
	}
	key := "pay.return.waiting"
	switch got.State {
	case payments.Paid:
		key = "pay.return.paid"
	case payments.Held:
		key = "pay.return.held"
	case payments.Failed, payments.Rejected, payments.Refunded:
		key = "pay.return.closed"
	}
	bot := ""
	if p.BotUser != "" {
		bot = "https://t.me/" + p.BotUser
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(code)
	_ = page().Execute(w, map[string]string{"Title": p.text(r.Context(), "pay.return.title"), "Line": p.text(r.Context(), key),
		"Back": p.text(r.Context(), "pay.return.back"), "Bot": bot})
}

func (p *Public) text(ctx context.Context, key string) string {
	if p.Text == nil {
		return key
	}
	return p.Text(ctx, key)
}

func status(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, payments.ErrNotFound), errors.Is(err, payments.ErrNotOffered):
		return http.StatusNotFound
	case errors.Is(err, payments.ErrInvalid):
		return http.StatusForbidden
	}
	return http.StatusServiceUnavailable
}

func (p *Public) hook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	// the driver may read the form itself
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	err = p.Engine.Webhook(r.Context(), r.PathValue("kind"), r.PathValue("id"), r, body)
	if code := status(err); code != http.StatusOK {
		if code == http.StatusServiceUnavailable {
			p.Log.Warn("payments: webhook", "kind", r.PathValue("kind"), "err", err)
		}
		w.WriteHeader(code)
		return
	}
	_, _ = io.WriteString(w, "OK")
}

// deposit takes a bank SMS: ForApp's JSON with X-API-Key, else Rikhtam's
// form with its key.
func (p *Public) deposit(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	source, key := bankfeed.ForApp, r.Header.Get("X-API-Key")
	var form url.Values
	if key == "" {
		source = bankfeed.Rikhtam
		if form, err = url.ParseQuery(string(body)); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		key = form.Get("key")
	}
	m, err := p.Engine.DepositKey(r.Context(), r.PathValue("id"), source, key)
	if errors.Is(err, payments.ErrNotFound) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err != nil {
		p.Log.Warn("payments: deposit", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	p.take(w, r, m, source, body, form)
}

func (p *Public) take(w http.ResponseWriter, r *http.Request, m payments.Method, source string, body []byte, form url.Values) {
	var in bankfeed.Deposit
	var err error
	at := arrived(r, p.Engine.Now())
	if source == bankfeed.ForApp {
		in, err = bankfeed.ParseForApp(body, at)
	} else {
		in, err = bankfeed.ParseRikhtam(form, at)
	}
	in.Arrived = at
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if in.Test {
		reply(w, http.StatusOK, map[string]any{"ok": true, "test": true})
		return
	}
	got, err := p.Engine.TakeDeposit(r.Context(), m, in)
	if err != nil {
		p.Log.Warn("payments: deposit", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable) // the app sends it again
		return
	}
	if in.Invoice != "" && got.Status != payments.DepositMatched {
		p.attach(w, r, got, in.Invoice)
		return
	}
	// Rikhtam reads 404 as "paid nothing"; ForApp gives up on any 4xx, and
	// the SMS is kept either way.
	if source == bankfeed.Rikhtam && got.Status != payments.DepositMatched {
		reply(w, http.StatusNotFound, map[string]any{"ok": false})
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// ReceivedAtHeader is set by the edge server on a call it kept and sent later.
const ReceivedAtHeader = "X-Edge-Received-At"

// arrived is when a call first came in: the edge's hint when it is readable,
// not in the future and at most 72 hours old, else now.
func arrived(r *http.Request, now time.Time) time.Time {
	at, err := time.Parse(time.RFC3339, r.Header.Get(ReceivedAtHeader))
	if err != nil || at.After(now) || now.Sub(at) > 72*time.Hour {
		return now
	}
	return at
}

// attach is the owner naming the payment in Rikhtam's app.
func (p *Public) attach(w http.ResponseWriter, r *http.Request, d payments.Deposit, invoice string) {
	id, ok := p.Engine.PaymentByCode(invoice)
	if !ok {
		reply(w, http.StatusNotFound, map[string]any{"ok": false})
		return
	}
	_, err := p.Engine.Attach(r.Context(), d.ID, id, 0)
	switch {
	case err == nil:
		reply(w, http.StatusOK, map[string]any{"ok": true})
	case errors.Is(err, payments.ErrState), errors.Is(err, payments.ErrInvalid):
		reply(w, http.StatusBadRequest, map[string]any{"ok": false}) // never acceptable
	case errors.Is(err, payments.ErrNotFound):
		reply(w, http.StatusNotFound, map[string]any{"ok": false})
	default:
		p.Log.Warn("payments: attach", "err", err)
		reply(w, http.StatusServiceUnavailable, map[string]any{"ok": false})
	}
}
