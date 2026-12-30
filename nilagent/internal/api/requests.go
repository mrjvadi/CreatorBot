package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/store"
)

type requestView struct {
	ID      int64           `json:"id"`
	Kind    requests.Kind   `json:"kind"`
	Trigger string          `json:"trigger"`
	Action  string          `json:"action"`
	Fields  requests.Fields `json:"fields"`
	By      int64           `json:"created_by"`
	At      time.Time       `json:"created_at"`
}

// scopeOf reads whose requests a route is about: a group's or a person's.
type scopeOf func(w http.ResponseWriter, r *http.Request) (chat, user int64, ok bool)

func ofGroup(w http.ResponseWriter, r *http.Request) (int64, int64, bool) {
	id, ok := groupID(w, r)
	return id, 0, ok
}

func ofPerson(w http.ResponseWriter, r *http.Request) (int64, int64, bool) {
	id, ok := person(w, r)
	if ok && id == 0 {
		panelapi.Fail(w, http.StatusBadRequest, "bad id")
		return 0, 0, false
	}
	return 0, id, ok
}

func (a *API) listRequests(scope scopeOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chat, user, ok := scope(w, r)
		if !ok {
			return
		}
		list, err := a.Store.Requests(r.Context(), chat, user)
		if err != nil {
			a.fail(w, "requests", err)
			return
		}
		items := []requestView{}
		for _, x := range list {
			items = append(items, requestView{x.ID, x.Kind, x.Trigger, x.Action, x.Fields, x.By, x.At})
		}
		panelapi.Reply(w, http.StatusOK, map[string]any{"items": items, "max": requests.MaxPerScope})
	}
}

func (a *API) removeRequest(scope scopeOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chat, user, ok := scope(w, r)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
		if err != nil || id <= 0 {
			panelapi.Fail(w, http.StatusBadRequest, "bad id")
			return
		}
		err = a.Store.DeleteRequest(r.Context(), chat, user, id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			panelapi.Fail(w, http.StatusNotFound, "not_found")
		case err != nil:
			a.fail(w, "delete request", err)
		default:
			a.Log.Info("request removed", "by", panelapi.From[int64](r), "request", id)
			panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
		}
	}
}
