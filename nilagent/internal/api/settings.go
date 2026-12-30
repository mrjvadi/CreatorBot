package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := a.Settings(r.Context())
	if err != nil {
		a.fail(w, "settings", err)
		return
	}
	panelapi.Reply(w, http.StatusOK, s)
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	var body json.RawMessage
	if !panelapi.Decode(w, r, &body) {
		return
	}
	stored, err := a.Settings(r.Context())
	if err != nil {
		a.fail(w, "settings", err)
		return
	}
	// What the body leaves out keeps its value.
	s, err := settings.Over(body, stored)
	if err != nil {
		panelapi.Fail(w, http.StatusBadRequest, "bad request body")
		return
	}
	s = s.Clean()
	if err := s.Validate(); err != nil {
		var invalid *settings.Invalid
		if errors.As(err, &invalid) {
			panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": invalid.Reason, "field": invalid.Field})
			return
		}
		a.fail(w, "settings", err)
		return
	}
	saved, err := a.Store.SaveSettings(r.Context(), s, a.Now())
	switch {
	case errors.Is(err, store.ErrVersion):
		panelapi.Fail(w, http.StatusConflict, "conflict")
	case err != nil:
		a.fail(w, "save settings", err)
	default:
		a.Log.Info("settings changed", "by", panelapi.From[int64](r), "version", saved.Version)
		panelapi.Reply(w, http.StatusOK, saved)
	}
}

func (a *API) models(w http.ResponseWriter, r *http.Request) {
	ids, err := a.Models.Models(r.Context())
	if err != nil {
		a.Log.Info("models", "err", err)
		panelapi.Fail(w, http.StatusBadGateway, "model_unreachable")
		return
	}
	type item struct {
		ID string `json:"id"`
	}
	items := []item{}
	for _, id := range ids {
		items = append(items, item{id})
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items})
}
