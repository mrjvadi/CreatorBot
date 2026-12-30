package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/store"
)

type personView struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Username  string     `json:"username"`
	FirstSeen *time.Time `json:"first_seen"`
	LastSeen  *time.Time `json:"last_seen"`
	Answers   int64      `json:"answers"`
	Allowed   bool       `json:"allowed"`
	Blocked   bool       `json:"blocked"`
	// Knows counts what was learned by kind; the values are the person's own.
	Knows    map[string]int `json:"knows"`
	Learning bool           `json:"learning"`
	Brief    briefView      `json:"brief"`
}

type briefView struct {
	On   bool `json:"on"`
	Hour int  `json:"hour"`
}

func viewPerson(p store.Person, knows map[string]int) personView {
	if knows == nil {
		knows = map[string]int{}
	}
	return personView{p.ID, p.Name, p.Username, p.FirstSeen, p.LastSeen, p.Answers, p.Allowed, p.Blocked,
		knows, p.Learning, briefView{p.BriefOn, p.BriefHour}}
}

func (a *API) people(w http.ResponseWriter, r *http.Request) {
	limit, offset := page(r)
	list, total, err := a.Store.People(r.Context(), limit, offset)
	if err != nil {
		a.fail(w, "people", err)
		return
	}
	ids := []int64{}
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	knows, err := a.Store.Known(r.Context(), ids)
	if err != nil {
		a.fail(w, "people", err)
		return
	}
	items := []personView{}
	for _, p := range list {
		items = append(items, viewPerson(p, knows[p.ID]))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (a *API) putPerson(w http.ResponseWriter, r *http.Request) {
	id, ok := person(w, r)
	if !ok {
		return
	}
	var body struct {
		Allowed *bool   `json:"allowed"`
		Blocked *bool   `json:"blocked"`
		Name    *string `json:"name"`
	}
	if !panelapi.Decode(w, r, &body) {
		return
	}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if utf8.RuneCountInString(name) > 100 {
			panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "at most 100 characters", "field": "name"})
			return
		}
		body.Name = &name
	}
	err := a.Store.Set(r.Context(), id, store.Change{Allowed: body.Allowed, Blocked: body.Blocked, Name: body.Name})
	if err != nil {
		a.fail(w, "change person", err)
		return
	}
	p, err := a.Store.Person(r.Context(), id)
	if err != nil {
		a.fail(w, "person", err)
		return
	}
	a.Log.Info("person changed", "by", panelapi.From[int64](r), "person", id)
	knows, err := a.Store.Known(r.Context(), []int64{id})
	if err != nil {
		a.fail(w, "person", err)
		return
	}
	panelapi.Reply(w, http.StatusOK, viewPerson(p, knows[id]))
}

func (a *API) erase(w http.ResponseWriter, r *http.Request) {
	id, ok := person(w, r)
	if !ok {
		return
	}
	if _, err := a.Store.Person(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		panelapi.Fail(w, http.StatusNotFound, "not_found")
		return
	}
	// The links are public, so they go first: what cannot be removed stays listed.
	if a.Links != nil {
		if err := a.Links.DeleteAll(r.Context(), id); err != nil {
			a.fail(w, "erase links", err)
			return
		}
	}
	if err := a.Store.Erase(r.Context(), id); err != nil {
		a.fail(w, "erase", err)
		return
	}
	a.Log.Info("person's data erased", "by", panelapi.From[int64](r), "person", id)
	panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
}

type runView struct {
	ID     int64 `json:"id"`
	Person struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"person"`
	At      time.Time `json:"at"`
	Ms      int64     `json:"ms"`
	Steps   int       `json:"steps"`
	Tools   []string  `json:"tools"`
	Tokens  int64     `json:"tokens"`
	Outcome string    `json:"outcome"`
	Error   string    `json:"error"`
	Group   *runGroup `json:"group"`
}

type runGroup struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

func (a *API) runs(w http.ResponseWriter, r *http.Request) {
	outcome := r.URL.Query().Get("outcome")
	switch outcome {
	case "", store.OK, store.Failed, store.Stopped, store.Limited:
	default:
		panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "ok, failed, stopped or limited", "field": "outcome"})
		return
	}
	limit, offset := page(r)
	list, total, err := a.Store.Runs(r.Context(), outcome, limit, offset)
	if err != nil {
		a.fail(w, "runs", err)
		return
	}
	items := []runView{}
	for _, x := range list {
		v := runView{ID: x.ID, At: x.Started, Ms: x.Took.Milliseconds(), Steps: x.Steps, Tools: panelapi.List(x.Tools),
			Tokens: x.Tokens, Outcome: x.Outcome, Error: x.Error}
		v.Person.ID, v.Person.Name = x.User, x.Name
		if x.Chat != 0 {
			v.Group = &runGroup{x.Chat, x.GroupTitle}
		}
		items = append(items, v)
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items, "total": total})
}
