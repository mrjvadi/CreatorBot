package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

type groupView struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Username  string    `json:"username"`
	State     string    `json:"state"`
	Present   bool      `json:"present"`
	Answering bool      `json:"answering"`
	JoinedAt  time.Time `json:"joined_at"`
	LastSeen  time.Time `json:"last_seen"`
	Answers   int64     `json:"answers"`
	Today     int       `json:"answers_today"`
}

type groupDetail struct {
	groupView
	Settings settings.Group    `json:"settings"`
	Adapted  *settings.Adapted `json:"adapted"`
}

func viewGroup(set settings.Settings, g store.Group) groupView {
	return groupView{g.ID, g.Title, g.Username, g.State, g.Present, set.Active && g.Present && set.Answers(g.ID, g.State),
		g.JoinedAt, g.LastSeen, g.Answers, g.Today}
}

func (a *API) today() string { return a.Now().In(a.Zone).Format("2006-01-02") }

// groupID reads the {id} of a group, which is negative.
func groupID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id >= 0 {
		panelapi.Fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}

func (a *API) groups(w http.ResponseWriter, r *http.Request) {
	set, err := a.Settings(r.Context())
	if err != nil {
		a.fail(w, "settings", err)
		return
	}
	limit, offset := page(r)
	list, total, err := a.Store.Groups(r.Context(), a.today(), limit, offset)
	if err != nil {
		a.fail(w, "groups", err)
		return
	}
	items := []groupView{}
	for _, g := range list {
		items = append(items, viewGroup(set, g))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items, "total": total, "reads_all_messages": a.ReadsAll()})
}

// load reads the group of the request.
func (a *API) load(w http.ResponseWriter, r *http.Request) (store.Group, bool) {
	id, ok := groupID(w, r)
	if !ok {
		return store.Group{}, false
	}
	g, err := a.Store.Group(r.Context(), id, a.today())
	switch {
	case errors.Is(err, store.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
	case err != nil:
		a.fail(w, "group", err)
	default:
		return g, true
	}
	return g, false
}

func (a *API) replyGroup(w http.ResponseWriter, r *http.Request, g store.Group) {
	set, err := a.Settings(r.Context())
	if err != nil {
		a.fail(w, "settings", err)
		return
	}
	panelapi.Reply(w, http.StatusOK, groupDetail{viewGroup(set, g), g.Settings.Clean(), g.Adapted})
}

func (a *API) group(w http.ResponseWriter, r *http.Request) {
	if g, ok := a.load(w, r); ok {
		a.replyGroup(w, r, g)
	}
}

type groupChange struct {
	State    *string                    `json:"state"`
	Settings map[string]json.RawMessage `json:"settings"`
	Reset    bool                       `json:"reset_adapted"`
}

// apply lays the change over the group: a key left out keeps its value, and a
// list or the features given replace the old ones.
func (c groupChange) apply(g store.Group) (string, settings.Group, error) {
	state := g.State
	if c.State != nil {
		state = *c.State
	}
	if state != "new" && state != "approved" && state != "blocked" {
		return "", g.Settings, &settings.Invalid{Field: "state", Reason: "new, approved or blocked"}
	}
	stored, err := json.Marshal(g.Settings)
	if err != nil {
		return "", g.Settings, err
	}
	merged := map[string]json.RawMessage{}
	if err := json.Unmarshal(stored, &merged); err != nil {
		return "", g.Settings, err
	}
	for key, value := range c.Settings {
		if _, known := merged[key]; !known || strings.TrimSpace(string(value)) == "null" {
			return "", g.Settings, &settings.Invalid{Field: "settings." + key, Reason: "unknown or empty"}
		}
		merged[key] = value
	}
	body, err := json.Marshal(merged)
	if err != nil {
		return "", g.Settings, err
	}
	var out settings.Group
	if err := json.Unmarshal(body, &out); err != nil {
		return "", g.Settings, &settings.Invalid{Field: "settings", Reason: "a value has the wrong type"}
	}
	out = out.Clean()
	return state, out, out.Validate()
}

func (a *API) putGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := a.load(w, r)
	if !ok {
		return
	}
	var change groupChange
	if !panelapi.Decode(w, r, &change) {
		return
	}
	state, set, err := change.apply(g)
	var invalid *settings.Invalid
	switch {
	case errors.As(err, &invalid):
		panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": invalid.Reason, "field": invalid.Field})
		return
	case err != nil:
		a.fail(w, "group", err)
		return
	}
	if err := a.Store.SaveGroup(r.Context(), g.ID, state, set); err != nil {
		a.fail(w, "save group", err)
		return
	}
	g.State, g.Settings = state, set
	if change.Reset {
		if err := a.Store.SetAdapted(r.Context(), g.ID, nil); err != nil {
			a.fail(w, "reset group", err)
			return
		}
		g.Adapted = nil
	}
	a.Log.Info("group changed", "by", panelapi.From[int64](r), "group", g.ID, "state", state)
	a.replyGroup(w, r, g)
}

func (a *API) deleteGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := a.load(w, r)
	if !ok {
		return
	}
	if err := a.Store.DeleteGroup(r.Context(), g.ID); err != nil {
		a.fail(w, "delete group", err)
		return
	}
	a.Log.Info("group forgotten", "by", panelapi.From[int64](r), "group", g.ID)
	panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
}
