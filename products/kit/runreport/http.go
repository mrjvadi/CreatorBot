package runreport

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/pgstore"
)

// Settings is the product's settings table.
type Settings interface {
	Settings(ctx context.Context) (map[string]string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// HTTP serves the panel's report routes:
//
//	GET  /api/runs?subject=&offset=      {items, total}
//	GET  /api/runs/{id}                  Report (rate limited)
//	GET  /api/runs/{id}/users?q=&offset= {items, total}
//	GET  /api/runs/{id}/users.csv
//	PUT  /api/runs/{id}/share            {shared}
//	GET  /api/limits?subject=            {run_id, limits}
//	PUT  /api/limits?subject=            limits
//	POST /api/limits/restart?subject=
//	GET  /api/report-settings            {items: [{key, on}]}
//	PUT  /api/report-settings/{key}      {value: "0"|"1"|""}
type HTTP struct {
	Store    *Store
	Settings Settings
	Allow    func(*http.Request) bool // may see reports and change limits
	// Caller identifies who asks, for the lookup rate limit.
	Caller func(*http.Request) int64
	// Metrics is what a run cannot measure; nil: everything is measured.
	Metrics func(Run) Metrics
	// Bot is the bot's @username without the @, for share links; nil or "":
	// unknown.
	Bot func() string
	// NoLimits leaves the limit routes out: the product keeps its limits in its
	// own forms.
	NoLimits bool
}

// SharePrefix starts the /start argument of a shared report.
const SharePrefix = "r_"

// PageSize is one page of runs or stays.
const PageSize = 50

// lookupsPerMinute bounds opening a report by id, per caller.
const lookupsPerMinute = 60

// csvRows bounds one export.
const csvRows = 100_000

type routes struct {
	HTTP
	lookups *Limiter
}

// Routes registers the routes on mux.
func Routes(mux *http.ServeMux, h HTTP) {
	x := &routes{HTTP: h, lookups: NewLimiter(lookupsPerMinute, h.Store.now)}
	paths := map[string]http.HandlerFunc{
		"GET /api/runs": x.list, "GET /api/runs/{id}": x.report, "GET /api/runs/{id}/users": x.users,
		"GET /api/runs/{id}/users.csv": x.export, "PUT /api/runs/{id}/share": x.share,
		"GET /api/report-settings": x.settings, "PUT /api/report-settings/{key}": x.setSetting,
	}
	if !h.NoLimits {
		paths["GET /api/limits"], paths["PUT /api/limits"], paths["POST /api/limits/restart"] = x.limits, x.setLimits, x.restart
	}
	for pattern, next := range paths {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if panelapi.Require(w, h.Allow != nil && h.Allow(r)) {
				next(w, r)
			}
		})
	}
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pgstore.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
	case errors.Is(err, pgstore.ErrInvalid):
		panelapi.Fail(w, http.StatusBadRequest, "invalid")
	default:
		panelapi.Fail(w, http.StatusInternalServerError, "internal")
	}
}

func (x *routes) visible(r *http.Request) (Visible, error) {
	rows, err := x.Settings.Settings(r.Context())
	return VisibleFrom(rows), err
}

func (x *routes) metrics(run Run) Metrics {
	if x.Metrics == nil {
		return Metrics{}
	}
	return x.Metrics(run)
}

func (x *routes) slow(w http.ResponseWriter, r *http.Request) bool {
	var who int64
	if x.Caller != nil {
		who = x.Caller(r)
	}
	if x.lookups.Allow(who) {
		return false
	}
	panelapi.Fail(w, http.StatusTooManyRequests, "rate_limited")
	return true
}

// open reads the run named in the path, within the lookup limit.
func (x *routes) open(w http.ResponseWriter, r *http.Request) (Run, Visible, bool) {
	if x.slow(w, r) {
		return Run{}, Visible{}, false
	}
	id, ok := ParseCode(r.PathValue("id"))
	if !ok {
		fail(w, pgstore.ErrNotFound)
		return Run{}, Visible{}, false
	}
	run, err := x.Store.Run(r.Context(), id)
	if err != nil {
		fail(w, err)
		return Run{}, Visible{}, false
	}
	v, err := x.visible(r)
	if err != nil {
		fail(w, err)
		return Run{}, Visible{}, false
	}
	return run, v, true
}

func offset(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	return max(n, 0)
}

type summary struct {
	ID         string     `json:"id"`
	Subject    string     `json:"subject"`
	Label      string     `json:"label"`
	State      string     `json:"state"`
	EndReason  string     `json:"end_reason,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	Viewers    *int       `json:"viewers,omitempty"`
	Joined     *int       `json:"joined,omitempty"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
}

func (x *routes) summarize(ctx context.Context, run Run, v Visible) (summary, error) {
	s := summary{ID: run.ID, Subject: run.Subject, Label: run.Label, State: x.Store.state(run), EndReason: run.EndReason}
	m := x.metrics(run)
	if v.Has(ShowTimes) {
		s.StartedAt = &run.StartedAt
	}
	if v.Has(ShowViewers) && !m.NoViews {
		s.Viewers = &run.Viewers
	}
	if v.Has(ShowMembers) && !m.NoMembers {
		s.Joined = &run.Members
	}
	gaps, err := x.Store.Gaps(ctx, run.ID)
	for _, g := range gaps {
		if g.ClosedAt == nil {
			s.ValidUntil = &g.ValidUntil
		}
	}
	return s, err
}

func (x *routes) list(w http.ResponseWriter, r *http.Request) {
	v, err := x.visible(r)
	if err != nil {
		fail(w, err)
		return
	}
	runs, total, err := x.Store.List(r.Context(), r.URL.Query().Get("subject"), PageSize, offset(r))
	if err != nil {
		fail(w, err)
		return
	}
	items := make([]summary, 0, len(runs))
	for _, run := range runs {
		s, err := x.summarize(r.Context(), run, v)
		if err != nil {
			fail(w, err)
			return
		}
		items = append(items, s)
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (x *routes) report(w http.ResponseWriter, r *http.Request) {
	run, v, ok := x.open(w, r)
	if !ok {
		return
	}
	out, err := x.Store.Report(r.Context(), run.ID, v, x.metrics(run))
	if err != nil {
		fail(w, err)
		return
	}
	if x.Bot != nil && x.Bot() != "" {
		out.ShareURL = "https://t.me/" + x.Bot() + "?start=" + SharePrefix + out.ID
	}
	panelapi.Reply(w, http.StatusOK, out)
}

// stays reads a page of people, refusing when the list is hidden.
func (x *routes) stays(w http.ResponseWriter, r *http.Request, limit int) ([]Stay, int, bool) {
	run, v, ok := x.open(w, r)
	if !ok {
		return nil, 0, false
	}
	if m := x.metrics(run); !v.Has(ShowUsers) || m.NoMembers || m.NoUsers {
		fail(w, pgstore.ErrNotFound)
		return nil, 0, false
	}
	user, _ := strconv.ParseInt(r.URL.Query().Get("q"), 10, 64)
	stays, total, err := x.Store.Stays(r.Context(), run.ID, v, user, limit, offset(r))
	if err != nil {
		fail(w, err)
		return nil, 0, false
	}
	return stays, total, true
}

func (x *routes) users(w http.ResponseWriter, r *http.Request) {
	stays, total, ok := x.stays(w, r, PageSize)
	if ok {
		if stays == nil {
			stays = []Stay{}
		}
		panelapi.Reply(w, http.StatusOK, map[string]any{"items": stays, "total": total})
	}
}

func (x *routes) export(w http.ResponseWriter, r *http.Request) {
	stays, _, ok := x.stays(w, r, csvRows)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="report.csv"`)
	_ = WriteCSV(w, stays) // the header is sent; a broken connection is all that can fail
}

func (x *routes) share(w http.ResponseWriter, r *http.Request) {
	run, _, ok := x.open(w, r)
	if !ok {
		return
	}
	var b struct {
		Shared bool `json:"shared"`
	}
	if !panelapi.Decode(w, r, &b) {
		return
	}
	if err := x.Store.Share(r.Context(), run.ID, b.Shared); err != nil {
		fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]bool{"shared": b.Shared})
}
