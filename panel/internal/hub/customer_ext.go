package hub

import (
	"net/http"

	"github.com/mrjvadi/panel/internal/console"
)

// Automatic renewal on the bot page: the owner turns it off (the bot runs to
// the end of the paid term) or back on while the term is still running.
// Creator decides ownership and the refusals (reasons term_over and
// not_renewable); the hub names the person from the session and passes the
// stable reason on so the app can say it in plain words.

func (h *Hub) mountRenewal(need func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("POST /api/instances/{id}/renewal/cancel", need(h.renewalCancel))
	h.mux.HandleFunc("POST /api/instances/{id}/renewal/resume", need(h.renewalResume))
}

func (h *Hub) renewalCancel(w http.ResponseWriter, r *http.Request, id int64) {
	h.renewalDo(w, r, id, func(rn console.Renewals) (any, error) {
		i, err := rn.RenewalCancel(r.Context(), console.User(id), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return toView(i), nil
	})
}

func (h *Hub) renewalResume(w http.ResponseWriter, r *http.Request, id int64) {
	h.renewalDo(w, r, id, func(rn console.Renewals) (any, error) {
		i, err := rn.RenewalResume(r.Context(), console.User(id), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return toView(i), nil
	})
}

func (h *Hub) renewalDo(w http.ResponseWriter, _ *http.Request, _ int64, fn func(console.Renewals) (any, error)) {
	rn, ok := h.cfg.Console.(console.Renewals)
	if !ok {
		fail(w, http.StatusServiceUnavailable, "console is not configured")
		return
	}
	h.answer(w, func() (any, error) { return fn(rn) })
}

func (h *Hub) mountCustomerVersions(need func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/instances/{id}/versions", need(func(w http.ResponseWriter, r *http.Request, id int64) {
		h.customerVersions(w, func(c console.CustomerVersions) (any, error) {
			return c.InstanceVersions(r.Context(), console.User(id), r.PathValue("id"), h.isAdmin(id))
		})
	}))
	h.mux.HandleFunc("POST /api/instances/{id}/versions", need(func(w http.ResponseWriter, r *http.Request, id int64) {
		var body struct {
			VersionID string `json:"version_id"`
			Key       string `json:"key"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.VersionID == "" || body.Key == "" || len(body.Key) > 200 {
			fail(w, http.StatusBadRequest, "version_id and key are required")
			return
		}
		h.customerVersions(w, func(c console.CustomerVersions) (any, error) {
			return c.SetInstanceVersion(r.Context(), console.User(id), r.PathValue("id"), body.VersionID, body.Key, h.isAdmin(id))
		})
	}))
}

func (h *Hub) customerVersions(w http.ResponseWriter, fn func(console.CustomerVersions) (any, error)) {
	c, ok := h.cfg.Console.(console.CustomerVersions)
	if !ok {
		fail(w, http.StatusServiceUnavailable, "console is not configured")
		return
	}
	h.answer(w, func() (any, error) { return fn(c) })
}
