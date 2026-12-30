package hub

import (
	"net/http"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The operator's «edge servers» page. creator owns the registry and checks
// every field; the hub only carries the request and its refusal.

func (h *Hub) mountEdges(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/admin/edges", admin(h.adminEdges))
	h.mux.HandleFunc("POST /api/admin/edges", admin(h.adminEdgeAdd))
	h.mux.HandleFunc("POST /api/admin/edges/settings", admin(h.adminEdgeSettings))
	h.mux.HandleFunc("POST /api/admin/edges/{id}", admin(h.adminEdgeUpdate))
	h.mux.HandleFunc("POST /api/admin/edges/{id}/join", admin(h.adminEdgeJoin))
	h.mux.HandleFunc("POST /api/admin/edges/{id}/remove", admin(h.adminEdgeRemove))
}

func (h *Hub) edges(w http.ResponseWriter, fn func(console.EdgeAdmin) (any, error)) {
	a, ok := h.cfg.Console.(console.EdgeAdmin)
	if !ok {
		fail(w, http.StatusNotImplemented, "edge servers are not available here")
		return
	}
	h.answer(w, func() (any, error) { return fn(a) })
}

func (h *Hub) adminEdges(w http.ResponseWriter, r *http.Request, _ int64) {
	h.edges(w, func(a console.EdgeAdmin) (any, error) {
		fleet, err := a.AdminEdges(r.Context())
		if err != nil {
			return nil, err
		}
		return noNulls(fleet), nil
	})
}

// noNulls: the page is never sent null lists.
func noNulls(f creatorv1.EdgeFleet) creatorv1.EdgeFleet {
	if f.Items == nil {
		f.Items = []creatorv1.EdgeServer{}
	}
	if f.Records == nil {
		f.Records = []creatorv1.DNSRecord{}
	}
	for i := range f.Records {
		if f.Records[i].Want == nil {
			f.Records[i].Want = []string{}
		}
		if f.Records[i].Seen == nil {
			f.Records[i].Seen = []string{}
		}
	}
	return f
}

func (h *Hub) adminEdgeAdd(w http.ResponseWriter, r *http.Request, _ int64) {
	var req creatorv1.EdgeAddRequest
	if !decode(w, r, &req) {
		return
	}
	h.edges(w, func(a console.EdgeAdmin) (any, error) { return a.AdminEdgeAdd(r.Context(), req) })
}

func (h *Hub) adminEdgeJoin(w http.ResponseWriter, r *http.Request, _ int64) {
	var req creatorv1.EdgeJoinRequest
	if !decode(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	h.edges(w, func(a console.EdgeAdmin) (any, error) { return a.AdminEdgeJoin(r.Context(), req) })
}

func (h *Hub) adminEdgeUpdate(w http.ResponseWriter, r *http.Request, _ int64) {
	var req creatorv1.EdgeUpdateRequest
	if !decode(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	h.edges(w, func(a console.EdgeAdmin) (any, error) { return a.AdminEdgeUpdate(r.Context(), req) })
}

func (h *Hub) adminEdgeRemove(w http.ResponseWriter, r *http.Request, _ int64) {
	var req creatorv1.EdgeRemoveRequest
	if !decode(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	h.edges(w, func(a console.EdgeAdmin) (any, error) { return a.AdminEdgeRemove(r.Context(), req) })
}

func (h *Hub) adminEdgeSettings(w http.ResponseWriter, r *http.Request, _ int64) {
	var req creatorv1.EdgeSettingsRequest
	if !decode(w, r, &req) {
		return
	}
	h.edges(w, func(a console.EdgeAdmin) (any, error) { return a.AdminEdgeSettings(r.Context(), req) })
}
