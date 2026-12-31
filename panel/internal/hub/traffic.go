package hub

import (
	"net/http"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Account traffic routes (LAW-TRAFFIC-01). The customer status route is how
// the console learns whether the purchase section is open; before the
// account passes its balance the section is not rendered at all.
func (h *Hub) mountTraffic(need, admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/traffic", need(h.trafficStatus))
	h.mux.HandleFunc("POST /api/traffic/purchase", need(h.trafficPurchase))
	h.mux.HandleFunc("GET /api/admin/traffic", admin(h.adminTraffic))
	h.mux.HandleFunc("POST /api/admin/traffic/edit", admin(h.adminTrafficEdit))
}

func (h *Hub) trafficConsole(w http.ResponseWriter) (console.TrafficConsole, bool) {
	c, ok := h.cfg.Console.(console.TrafficConsole)
	if !ok {
		fail(w, http.StatusNotImplemented, "traffic is unavailable")
	}
	return c, ok
}

func (h *Hub) trafficStatus(w http.ResponseWriter, r *http.Request, id int64) {
	if c, ok := h.trafficConsole(w); ok {
		h.answer(w, func() (any, error) { return c.TrafficStatus(r.Context(), console.User(id)) })
	}
}

func (h *Hub) trafficPurchase(w http.ResponseWriter, r *http.Request, id int64) {
	var req creatorv1.TrafficPurchase
	if c, ok := h.trafficConsole(w); ok && decode(w, r, &req) {
		req.User = console.User(id) // the session names the buyer, never the body
		h.answer(w, func() (any, error) { return c.TrafficPurchase(r.Context(), req) })
	}
}

func (h *Hub) adminTraffic(w http.ResponseWriter, r *http.Request, _ int64) {
	if c, ok := h.trafficConsole(w); ok {
		h.answer(w, func() (any, error) { return c.AdminTraffic(r.Context()) })
	}
}

func (h *Hub) adminTrafficEdit(w http.ResponseWriter, r *http.Request, id int64) {
	var req creatorv1.AdminTrafficEdit
	if c, ok := h.trafficConsole(w); ok && decode(w, r, &req) {
		req.Actor = console.User(id) // the session names the editor, never the body
		h.answer(w, func() (any, error) { return c.AdminTrafficEdit(r.Context(), req) })
	}
}
