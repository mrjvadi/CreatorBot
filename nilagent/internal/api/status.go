package api

import (
	"net/http"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/probe"
)

type botView struct {
	Username         string `json:"username"`
	OK               bool   `json:"ok"`
	Error            string `json:"error"`
	ReadsAllMessages bool   `json:"reads_all_messages"`
}

type todayView struct {
	People  int   `json:"people"`
	Answers int   `json:"answers"`
	Failed  int   `json:"failed"`
	AvgMs   int64 `json:"avg_ms"`
}

type dayView struct {
	Day     string `json:"day"`
	Answers int    `json:"answers"`
	Failed  int    `json:"failed"`
}

type statusView struct {
	Bot     botView     `json:"bot"`
	Model   probe.Check `json:"model"`
	Search  probe.Check `json:"search"`
	Browser probe.Check `json:"browser"`
	Prices  probe.Check `json:"prices"`
	Today   todayView   `json:"today"`
	Week    []dayView   `json:"week"`
	Active  bool        `json:"active"`
	// Limited is since when the model's limit is reached; null when it is not.
	Limited *time.Time `json:"model_limited_since"`
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	set, err := a.Settings(r.Context())
	if err != nil {
		a.fail(w, "settings", err)
		return
	}
	today, week, err := a.Store.Stats(r.Context(), a.Now(), a.Zone.String())
	if err != nil {
		a.fail(w, "stats", err)
		return
	}
	checks := a.Probe.Last(r.Context())
	out := statusView{Active: set.Active, Model: checks.Model, Search: checks.Search, Browser: checks.Browser, Prices: checks.Prices,
		Today: todayView{today.People, today.Answers, today.Failed, today.AvgMs}, Week: []dayView{}}
	out.Bot.Username, out.Bot.OK, out.Bot.Error = a.Identity()
	out.Bot.ReadsAllMessages = a.ReadsAll()
	for _, d := range week {
		out.Week = append(out.Week, dayView(d))
	}
	if a.Quota != nil {
		if since := a.Quota.Since(); !since.IsZero() {
			out.Limited = &since
		}
	}
	panelapi.Reply(w, http.StatusOK, out)
}

func (a *API) check(w http.ResponseWriter, r *http.Request) {
	c := a.Probe.Run(r.Context())
	panelapi.Reply(w, http.StatusOK, map[string]probe.Check{"model": c.Model, "search": c.Search, "browser": c.Browser, "prices": c.Prices})
}
