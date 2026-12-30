package lang

import (
	"errors"
	"net/http"

	"github.com/mrjvadi/products/kit/panelapi"
)

// Access is what the product supplies to serve /api/lang. Both are required.
type Access struct {
	// Can says whether the request's admin has the settings permission.
	Can func(*http.Request) bool
	// Audit records a change in the product's audit log.
	Audit func(r *http.Request, key, value string)
}

type state struct {
	Lang      string   `json:"lang"`
	Allowed   []string `json:"allowed"`
	Languages []Lang   `json:"languages"`
}

// Routes mounts GET and PUT /api/lang on a product panel, behind its gate.
func (b *Bot) Routes(mux *http.ServeMux, a Access) error {
	if a.Can == nil || a.Audit == nil {
		return errors.New("lang: Can and Audit are required")
	}
	handle := func(pattern string, f http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if panelapi.Require(w, a.Can(r)) {
				f(w, r)
			}
		})
	}
	handle("GET /api/lang", b.get)
	handle("PUT /api/lang", func(w http.ResponseWriter, r *http.Request) { b.put(w, r, a) })
	return nil
}

func (b *Bot) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s := state{Lang: b.Code(ctx), Allowed: []string{}, Languages: b.Bundle.Languages()}
	for _, l := range b.Allowed(ctx) {
		s.Allowed = append(s.Allowed, l.Code)
	}
	panelapi.Reply(w, http.StatusOK, s)
}

// put changes what the body names: "lang", "allowed", or both.
func (b *Bot) put(w http.ResponseWriter, r *http.Request, a Access) {
	var body struct {
		Lang    string    `json:"lang"`
		Allowed *[]string `json:"allowed"`
	}
	if !panelapi.Decode(w, r, &body) {
		return
	}
	var err error
	if body.Allowed != nil {
		err = b.SetAllowed(r.Context(), *body.Allowed)
	}
	if err == nil && body.Lang != "" {
		err = b.Set(r.Context(), body.Lang)
	}
	switch {
	case errors.Is(err, ErrUnknown):
		panelapi.Fail(w, http.StatusBadRequest, "unknown_lang")
	case err != nil:
		b.o.Log.Error("the bot's language could not be saved", "err", err)
		panelapi.Fail(w, http.StatusInternalServerError, "failed")
	default:
		if body.Lang != "" {
			a.Audit(r, SettingKey, body.Lang)
		}
		b.get(w, r)
	}
}
