package hub

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/mrjvadi/panel/internal/console"
)

// GET /api/admin/reports?days=7|30|90 (default 30): the operator's trends,
// computed by creator. Admin only, read only. Anything but the three windows is
// refused here, before a request is made.
func (h *Hub) adminReports(w http.ResponseWriter, r *http.Request, _ int64) {
	days := 30
	if v := strings.TrimSpace(r.URL.Query().Get("days")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 7 && n != 30 && n != 90) {
			fail(w, http.StatusBadRequest, "days must be 7, 30 or 90")
			return
		}
		days = n
	}
	c, ok := h.cfg.Console.(console.Reports)
	if !ok {
		fail(w, http.StatusServiceUnavailable, "reports are not configured")
		return
	}
	h.answer(w, func() (any, error) { return c.AdminReports(r.Context(), days) })
}
