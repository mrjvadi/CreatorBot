package features

import (
	"errors"
	"net/http"

	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/panelapi"
)

// HTTP is what the panel routes need.
type HTTP struct {
	Service *Service
	// Allow says whether the caller may manage the settings. Required.
	Allow func(*http.Request) bool
	// Audit records an accepted change in a product that keeps an audit log;
	// nil records nothing.
	Audit func(r *http.Request, key, value string)
	// Words translates the list to the panel's language (?lang=); nil: as
	// declared.
	Words *lang.Bundle
}

type view struct {
	Key     string `json:"key"`
	Group   string `json:"group"`
	Fa      string `json:"fa"`
	HelpFa  string `json:"help_fa"`
	Default bool   `json:"default"`
	On      bool   `json:"on"` // the feature's own switch
	Parent  string `json:"parent,omitempty"`
	Warn    string `json:"warn,omitempty"`
}

// Routes registers GET /api/features and PUT /api/features/{key} with body
// {"value": "0"|"1"|""}. Both answer {"items": [...]}.
func Routes(m *http.ServeMux, h HTTP) {
	m.HandleFunc("GET /api/features", func(w http.ResponseWriter, r *http.Request) {
		if panelapi.Require(w, h.Allow(r)) {
			h.list(w, r)
		}
	})
	m.HandleFunc("PUT /api/features/{key}", h.put)
}

func (h HTTP) list(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Service.store.Settings(r.Context())
	if err != nil {
		h.Service.log.Warn("features: listing", "err", err)
		panelapi.Fail(w, http.StatusInternalServerError, "internal")
		return
	}
	set := h.Service.catalogue.Read(rows)
	shown := h.Service.catalogue
	if code := r.URL.Query().Get("lang"); h.Words != nil && h.Words.Has(code) {
		shown = shown.In(h.Words, code)
	}
	items := make([]view, 0, len(shown))
	for _, f := range shown {
		items = append(items, view{f.Key, f.Group, f.Fa, f.HelpFa, f.Default, set.Own(f.Key), f.Parent, f.Warn})
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items})
}

func (h HTTP) put(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Value string `json:"value"`
	}
	if !panelapi.Require(w, h.Allow(r)) || !panelapi.Decode(w, r, &body) {
		return
	}
	key := r.PathValue("key")
	err := h.Service.Change(r.Context(), key, body.Value)
	switch {
	case errors.Is(err, ErrUnknownKey):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
	case errors.Is(err, ErrBadValue):
		panelapi.Fail(w, http.StatusBadRequest, "invalid")
	case err != nil:
		h.Service.log.Warn("features: changing", "key", key, "err", err)
		panelapi.Fail(w, http.StatusInternalServerError, "internal")
	default:
		if h.Audit != nil {
			h.Audit(r, key, body.Value)
		}
		h.list(w, r)
	}
}
