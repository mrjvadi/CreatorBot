package hub

import (
	"net/http"

	"github.com/mrjvadi/panel/internal/console"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

func (h *Hub) mountCatalog(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/admin/catalog", admin(h.adminCatalog))
	h.mux.HandleFunc("POST /api/admin/catalog/plans", admin(h.adminPlanCreate))
	h.mux.HandleFunc("POST /api/admin/catalog/visibility", admin(h.adminCatalogVisibility))
}

func (h *Hub) catalogAdmin(w http.ResponseWriter) (console.CatalogAdmin, bool) {
	c, ok := h.cfg.Console.(console.CatalogAdmin)
	if !ok {
		fail(w, http.StatusNotImplemented, "catalog management is unavailable")
	}
	return c, ok
}

func (h *Hub) adminCatalog(w http.ResponseWriter, r *http.Request, _ int64) {
	if c, ok := h.catalogAdmin(w); ok {
		h.answer(w, func() (any, error) { return c.AdminCatalog(r.Context()) })
	}
}

func (h *Hub) adminPlanCreate(w http.ResponseWriter, r *http.Request, _ int64) {
	var req creatorv1.AdminPlanCreate
	if c, ok := h.catalogAdmin(w); ok && decode(w, r, &req) {
		h.answer(w, func() (any, error) { return c.AdminPlanCreate(r.Context(), req) })
	}
}

func (h *Hub) adminCatalogVisibility(w http.ResponseWriter, r *http.Request, _ int64) {
	var req creatorv1.AdminCatalogVisibility
	if c, ok := h.catalogAdmin(w); ok && decode(w, r, &req) {
		h.answer(w, func() (any, error) { return c.AdminCatalogVisibility(r.Context(), req) })
	}
}
