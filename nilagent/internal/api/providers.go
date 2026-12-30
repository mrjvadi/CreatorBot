package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/providers"
	"github.com/mrjvadi/nilagent/internal/store"
)

const maxProviders = 30

type providerView struct {
	store.Provider
	HasKey bool `json:"has_key"`
}

func view(p store.Provider) providerView { return providerView{p, len(p.Sealed) > 0} }

// providerChange is a new provider, or the fields of one to change.
type providerChange struct {
	Kind     *string `json:"kind"`
	Name     *string `json:"name"`
	BaseURL  *string `json:"base_url"`
	Model    *string `json:"model"`
	Key      *string `json:"key"`
	Enabled  *bool   `json:"enabled"`
	Position *int    `json:"position"`
}

func (a *API) listProviders(w http.ResponseWriter, r *http.Request) {
	all, err := a.Store.Providers(r.Context())
	if err != nil {
		a.fail(w, "providers", err)
		return
	}
	items := []providerView{}
	for _, p := range all {
		items = append(items, view(p))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"seal_ready": a.Providers.Box.Available(), "items": items})
}

func (a *API) postProvider(w http.ResponseWriter, r *http.Request) {
	all, err := a.Store.Providers(r.Context())
	if err != nil {
		a.fail(w, "providers", err)
		return
	}
	if len(all) >= maxProviders {
		panelapi.Fail(w, http.StatusConflict, "too_many")
		return
	}
	a.saveProvider(w, r, store.Provider{Enabled: true}, http.StatusCreated)
}

func (a *API) oneProvider(w http.ResponseWriter, r *http.Request) (store.Provider, bool) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return store.Provider{}, false
	}
	p, err := a.Store.Provider(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
		return p, false
	case err != nil:
		a.fail(w, "provider", err)
		return p, false
	}
	return p, true
}

func (a *API) putProvider(w http.ResponseWriter, r *http.Request) {
	if p, ok := a.oneProvider(w, r); ok {
		a.saveProvider(w, r, p, http.StatusOK)
	}
}

func (c providerChange) apply(p *store.Provider) {
	for from, to := range map[*string]*string{c.Kind: &p.Kind, c.Name: &p.Name, c.BaseURL: &p.BaseURL, c.Model: &p.Model} {
		if from != nil {
			*to = strings.TrimSpace(*from)
		}
	}
	if c.Enabled != nil {
		p.Enabled = *c.Enabled
	}
	if c.Position != nil {
		p.Position = *c.Position
	}
}

// invalidProvider names the first field that cannot be stored.
func invalidProvider(p store.Provider) string {
	u, err := url.Parse(p.BaseURL)
	length := func(s string, hi int) bool { n := utf8.RuneCountInString(s); return n >= 1 && n <= hi }
	switch {
	case !slices.Contains(providers.Kinds(), p.Kind):
		return "kind"
	case !length(p.Name, 60):
		return "name"
	case err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil || len(p.BaseURL) > 300:
		return "base_url"
	case !length(p.Model, 200):
		return "model"
	case p.Position < 0 || p.Position > 1000:
		return "position"
	}
	return ""
}

func (a *API) saveProvider(w http.ResponseWriter, r *http.Request, p store.Provider, status int) {
	var change providerChange
	if !panelapi.Decode(w, r, &change) {
		return
	}
	kind, address := p.Kind, p.BaseURL
	change.apply(&p)
	if field := invalidProvider(p); field != "" {
		panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid value", "field": field})
		return
	}
	// A kept key belongs to its place: it is not carried to another address or
	// kind without being typed again.
	if change.Key == nil && len(p.Sealed) > 0 && (p.Kind != kind || p.BaseURL != address) {
		panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "enter the key again", "field": "key"})
		return
	}
	if !a.seal(w, &p, change.Key) {
		return
	}
	saved, err := a.Store.SaveProvider(r.Context(), p)
	if err != nil {
		a.fail(w, "save provider", err)
		return
	}
	a.Log.Info("provider saved", "by", panelapi.From[int64](r), "provider", saved.ID, "kind", saved.Kind)
	panelapi.Reply(w, status, view(saved))
}

// seal encrypts a new key; "" removes the stored one.
func (a *API) seal(w http.ResponseWriter, p *store.Provider, key *string) bool {
	switch {
	case key == nil:
		return true
	case *key == "":
		p.Sealed = nil
		return true
	case len(*key) > 500:
		panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid value", "field": "key"})
		return false
	case !a.Providers.Box.Available():
		panelapi.Fail(w, http.StatusServiceUnavailable, "no_seal_key")
		return false
	}
	sealed, err := a.Providers.Box.Seal(*key, providers.Place(p.Kind))
	if err != nil {
		a.fail(w, "seal", err)
		return false
	}
	p.Sealed = sealed
	return true
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return
	}
	switch err := a.Store.DeleteProvider(r.Context(), id); {
	case errors.Is(err, store.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
	case err != nil:
		a.fail(w, "delete provider", err)
	default:
		a.Log.Info("provider deleted", "by", panelapi.From[int64](r), "provider", id)
		panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (a *API) testProvider(w http.ResponseWriter, r *http.Request) {
	p, ok := a.oneProvider(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	start := a.Now()
	err := a.Providers.Test(ctx, p)
	out := map[string]any{"ok": err == nil, "ms": a.Now().Sub(start).Milliseconds(), "error": ""}
	if err != nil {
		out["error"] = "server"
		var failed *providers.Error
		if errors.As(err, &failed) {
			out["error"] = failed.Class
		}
	}
	panelapi.Reply(w, http.StatusOK, out)
}
