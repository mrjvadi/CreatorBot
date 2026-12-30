package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/store"
)

type learnedView struct {
	ID       int64      `json:"id"`
	Class    string     `json:"class"`
	Intent   string     `json:"intent"`
	Style    string     `json:"style"`
	Answers  []string   `json:"answers"`
	Steps    [][]string `json:"steps"`
	Rude     int        `json:"rude"`
	Tool     string     `json:"tool"`
	Phrases  []string   `json:"phrases"`
	Uses     int64      `json:"uses"`
	LastUsed time.Time  `json:"last_used"`
	Created  time.Time  `json:"created_at"`
	Expires  *time.Time `json:"expires_at"`
}

func viewLearned(row store.LearnedRow) learnedView {
	e := row.Entry
	v := learnedView{ID: e.ID, Class: e.Class, Intent: e.Intent, Style: e.Style, Answers: panelapi.List(e.Data.Answers),
		Steps: panelapi.List(e.Data.Steps), Rude: e.Data.Rude, Tool: e.Data.Tool, Phrases: panelapi.List(row.Phrases),
		Uses: e.Uses, LastUsed: e.LastUsed, Created: e.Created}
	if !e.Expires.IsZero() {
		v.Expires = &e.Expires
	}
	return v
}

// numbers of one period.
type numbers struct {
	Answered      int64 `json:"answered_from_memory"`
	LearningCalls int64 `json:"learning_calls"`
	ModelCalls    int64 `json:"model_calls"`
	Probes        int64 `json:"probes"`
}

func (a *API) numbers(ctx context.Context, days int) (numbers, error) {
	now := a.Now().In(a.Zone)
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, a.Zone).AddDate(0, 0, 1-days)
	counts, err := a.Store.Counts(ctx, since.Format("2006-01-02"))
	if err != nil {
		return numbers{}, err
	}
	steps, err := a.Store.ModelSteps(ctx, since)
	return numbers{Answered: counts.Answered, LearningCalls: counts.Calls, ModelCalls: steps + counts.Calls, Probes: counts.Probes}, err
}

func (a *API) listLearned(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	class := q.Get("class")
	if !slices.Contains([]string{"", learned.Talk, learned.Live}, class) {
		unprocessable(w, "class", "talk, fact or live")
		return
	}
	limit, offset := page(r)
	list, total, err := a.Store.ListLearned(r.Context(), strings.TrimSpace(q.Get("q")), class, limit, offset)
	if err != nil {
		a.fail(w, "learned", err)
		return
	}
	today, err := a.numbers(r.Context(), 1)
	if err != nil {
		a.fail(w, "learned", err)
		return
	}
	month, err := a.numbers(r.Context(), 30)
	if err != nil {
		a.fail(w, "learned", err)
		return
	}
	items := []learnedView{}
	for _, row := range list {
		items = append(items, viewLearned(row))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items, "total": total, "today": today, "days30": month})
}

type learnedChange struct {
	Answers *[]string   `json:"answers"`
	Steps   *[][]string `json:"steps"`
}

// screened reports whether every answer may be kept.
func (a *API) screened(list []string) bool {
	return len(list) >= 1 && len(list) <= learned.MaxAnswers && !slices.ContainsFunc(list, func(t string) bool {
		return !learned.Screen(t) || a.Leaks.Leaks(t)
	})
}

// apply lays an operator's correction over what is kept; the field is named
// when it cannot be.
func (a *API) apply(e learned.Entry, c learnedChange) (learned.Data, string) {
	d := e.Data
	if c.Answers != nil {
		if d.Rude > 0 || !a.screened(*c.Answers) {
			return d, "answers"
		}
		d.Answers = *c.Answers
	}
	if c.Steps != nil {
		if d.Rude == 0 || len(*c.Steps) != 3 || slices.ContainsFunc(*c.Steps, func(s []string) bool { return !a.screened(s) }) {
			return d, "steps"
		}
		d.Steps = *c.Steps
	}
	return d, ""
}

func (a *API) putLearned(w http.ResponseWriter, r *http.Request) {
	id, ok := person(w, r)
	if !ok {
		return
	}
	var change learnedChange
	if !panelapi.Decode(w, r, &change) {
		return
	}
	e, err := a.Store.Learned(r.Context(), id)
	if err == nil {
		data, field := a.apply(e, change)
		if field != "" {
			unprocessable(w, field, "answers without a link or @, with Latin digits and within the limits")
			return
		}
		err = a.Store.SetData(r.Context(), id, data)
	}
	a.changed(w, r, "learned changed", id, err)
}

func (a *API) deleteLearned(w http.ResponseWriter, r *http.Request) {
	id, ok := person(w, r)
	if !ok {
		return
	}
	if id == 0 {
		panelapi.Fail(w, http.StatusBadRequest, "bad id")
		return
	}
	a.changed(w, r, "learned removed", id, a.Store.DropLearned(r.Context(), id))
}

func (a *API) deleteAllLearned(w http.ResponseWriter, r *http.Request) {
	a.changed(w, r, "everything learned removed", 0, a.Store.DropLearned(r.Context(), 0))
}

func (a *API) changed(w http.ResponseWriter, r *http.Request, what string, id int64, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
	case err != nil:
		a.fail(w, what, err)
	default:
		a.Log.Info(what, "by", panelapi.From[int64](r), "id", id)
		panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
