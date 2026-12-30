package hub

import (
	"net/http"
	"strconv"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Reports by id. Under /api/ads a report is asked for as the signed-in person;
// under /api/admin/ads as an operator, and only there are the people listed.
// The ads service checks both again.

func (h *Hub) mountAdReports(need, admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	type handler = func(http.ResponseWriter, *http.Request, console.AdReports, int64, string)
	// user is who the service is asked for: "" is an operator.
	with := func(guard func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc, operator bool, fn handler) http.HandlerFunc {
		return guard(func(w http.ResponseWriter, r *http.Request, id int64) {
			reports, ok := h.cfg.Ads.(console.AdReports)
			if !ok {
				fail(w, http.StatusServiceUnavailable, "ads is not configured")
				return
			}
			user := console.User(id)
			if operator {
				user = ""
			}
			fn(w, r, reports, id, user)
		})
	}
	list := func(w http.ResponseWriter, r *http.Request, p console.AdReports, _ int64, user string) {
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		campaign, _ := strconv.ParseInt(q.Get("campaign"), 10, 64)
		h.answer(w, func() (any, error) {
			return p.Reports(r.Context(), adsv1.ReportsRequest{User: user, Instance: r.PathValue("id"), Campaign: max(campaign, 0), Query: q.Get("q"), Offset: max(offset, 0)})
		})
	}
	get := func(w http.ResponseWriter, r *http.Request, p console.AdReports, _ int64, user string) {
		h.answer(w, func() (any, error) { return p.Report(r.Context(), user, r.PathValue("rid")) })
	}
	share := func(w http.ResponseWriter, r *http.Request, p console.AdReports, id int64, user string) {
		var req struct {
			On bool `json:"on"`
		}
		if !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) {
			return p.ShareReport(r.Context(), user, r.PathValue("rid"), req.On, console.User(id))
		})
	}
	limits := func(w http.ResponseWriter, r *http.Request, p console.AdReports, _ int64, user string) {
		h.answer(w, func() (any, error) { return p.ReportLimits(r.Context(), user, r.PathValue("rid")) })
	}
	saveLimits := func(w http.ResponseWriter, r *http.Request, p console.AdReports, id int64, user string) {
		var req adsv1.ReportLimits
		if !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) {
			return p.SaveReportLimits(r.Context(), user, r.PathValue("rid"), req, console.User(id))
		})
	}

	for _, side := range []struct {
		prefix   string
		guard    func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc
		operator bool
	}{{"/api/ads", need, false}, {"/api/admin/ads", admin, true}} {
		route := func(pattern string, fn handler) { h.mux.HandleFunc(pattern, with(side.guard, side.operator, fn)) }
		route("GET "+side.prefix+"/reports", list)
		route("GET "+side.prefix+"/reports/{rid}", get)
		route("PUT "+side.prefix+"/reports/{rid}/share", share)
		route("GET "+side.prefix+"/reports/{rid}/limits", limits)
		route("PUT "+side.prefix+"/reports/{rid}/limits", saveLimits)
	}
	h.mux.HandleFunc("GET /api/instances/{id}/reports", with(need, false, list))

	h.mux.HandleFunc("GET /api/admin/ads/reports/{rid}/users", with(admin, true, func(w http.ResponseWriter, r *http.Request, p console.AdReports, _ int64, _ string) {
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		h.answer(w, func() (any, error) {
			return p.ReportUsers(r.Context(), adsv1.ReportUsersRequest{ID: r.PathValue("rid"), Query: q.Get("q"), Offset: max(offset, 0), All: q.Get("all") == "1"})
		})
	}))
	h.mux.HandleFunc("GET /api/admin/ads/report-sections", with(admin, true, func(w http.ResponseWriter, r *http.Request, p console.AdReports, _ int64, _ string) {
		h.answer(w, func() (any, error) { return p.ReportSections(r.Context()) })
	}))
	h.mux.HandleFunc("PUT /api/admin/ads/report-sections", with(admin, true, func(w http.ResponseWriter, r *http.Request, p console.AdReports, id int64, _ string) {
		var req adsv1.ReportSections
		if !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) { return p.SaveReportSections(r.Context(), req.Hidden, console.User(id)) })
	}))
}
