package hub

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/mrjvadi/panel/internal/baseprog"
)

// Who may use each baseProg service: the platform's admins («خصوصی»), the
// customers («عمومی»), both or nobody. baseprog.Access decides; this is where
// an admin changes it and asks for a service to be checked.

// serviceAccessView is one service on the admin's page, whether it is
// reporting or not.
type serviceAccessView struct {
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	Documented    bool            `json:"documented"`
	Instances     int             `json:"instances"`
	Versions      []string        `json:"versions"`
	Endpoints     []string        `json:"endpoints"`
	Private       bool            `json:"private"`
	Public        bool            `json:"public"`
	Unread        bool            `json:"unread"`         // the store could not say
	Blocked       string          `json:"blocked"`        // why nothing can be switched on
	PublicBlocked string          `json:"public_blocked"` // why public cannot
	Checkable     bool            `json:"checkable"`
	Check         *baseprog.Check `json:"check"`
}

// policy is the switches in force; nil (no Redis) answers the defaults.
func (h *Hub) policy() *baseprog.Policy {
	if db, ok := h.cfg.PanelAuth.(baseprog.Storage); ok {
		h.cfg.ServiceKeys.UseStore(db)
	}
	return h.cfg.ServiceKeys.Policy()
}

// accessNames is every service the page shows: the documented ones in the
// catalogue's order, then whatever else reports.
func accessNames(items []baseprog.Service) []string {
	var names, extra []string
	for _, d := range baseprog.Catalogue() {
		names = append(names, d.Name)
	}
	for _, s := range items {
		if _, documented := baseprog.Doc(s.Name); !documented && baseprog.ValidName(s.Name) {
			extra = append(extra, s.Name)
		}
	}
	slices.Sort(extra)
	return append(names, slices.Compact(extra)...)
}

func (h *Hub) serviceAccessViews(ctx context.Context, items []baseprog.Service, discovery bool) []serviceAccessView {
	names := accessNames(items)
	out := make([]serviceAccessView, 0, len(names))
	for _, name := range names {
		out = append(out, h.serviceAccessView(ctx, name, items, discovery))
	}
	return out
}

func (h *Hub) serviceAccessView(ctx context.Context, name string, items []baseprog.Service, discovery bool) serviceAccessView {
	v := serviceAccessView{Name: name, Title: name, Versions: []string{}, Endpoints: []string{}}
	doc, documented := baseprog.Doc(name)
	if documented {
		v.Title, v.Description, v.Documented, v.Checkable = doc.Title, doc.Description, true, doc.Probe != nil
	}
	for _, s := range items {
		if s.Name != name {
			continue
		}
		v.Instances += s.Instances
		v.Versions = append(v.Versions, s.Version)
		v.Endpoints = append(v.Endpoints, s.Endpoints...)
		if !documented && v.Description == "" {
			v.Description = s.Description
		}
	}
	slices.Sort(v.Endpoints)
	v.Endpoints = slices.Compact(v.Endpoints)
	access, known := h.policy().Read(ctx, name)
	v.Private, v.Public, v.Unread = access.Private, access.Public, !known
	facts := baseprog.Facts{Documented: documented, Discovery: discovery, Instances: v.Instances}
	if db, ok := h.cfg.PanelAuth.(baseprog.Storage); ok && v.Checkable {
		check, err := baseprog.ReadCheck(ctx, db, name)
		v.Check, facts.Check, v.Unread = check, check, v.Unread || err != nil
	}
	v.Blocked, v.PublicBlocked = facts.Blocked(), facts.PublicBlocked()
	return v
}

// ownerService is what both changes need: a platform admin, Redis, and a
// service that exists. An operator may look but not change.
func (h *Hub) ownerService(w http.ResponseWriter, r *http.Request, id int64) (name string, items []baseprog.Service, discovery bool, db baseprog.Storage, ok bool) {
	if !h.isAdmin(id) {
		fail(w, http.StatusForbidden, baseprog.Text("owner_only"))
		return
	}
	if db, ok = h.cfg.PanelAuth.(baseprog.Storage); !ok {
		fail(w, http.StatusServiceUnavailable, baseprog.Text("no_store"))
		return
	}
	name = r.PathValue("service")
	items, discovery = h.discovered(r.Context())
	if !slices.Contains(accessNames(items), name) {
		// With discovery down an undocumented service is not listed, yet it
		// must still be possible to switch it off.
		if discovery || !baseprog.ValidName(name) {
			fail(w, http.StatusNotFound, baseprog.Text("no_service"))
			ok = false
		}
	}
	return
}

func (h *Hub) baseProgAccess(w http.ResponseWriter, r *http.Request, id int64) {
	name, items, discovery, _, ok := h.ownerService(w, r, id)
	if !ok {
		return
	}
	var req struct {
		Private *bool `json:"private"`
		Public  *bool `json:"public"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Private == nil || req.Public == nil {
		fail(w, http.StatusBadRequest, baseprog.Text("both_required"))
		return
	}
	ctx := r.Context()
	view := h.serviceAccessView(ctx, name, items, discovery)
	// Only what goes from off to on is judged: off is always allowed, and what
	// is already on stays as it is.
	var reason []string
	if *req.Private && !view.Private && view.Blocked != "" {
		reason = append(reason, view.Blocked)
	}
	if *req.Public && !view.Public && view.PublicBlocked != "" {
		reason = append(reason, view.PublicBlocked)
	}
	if len(reason) == 0 && view.Unread && (*req.Private || *req.Public) {
		fail(w, http.StatusServiceUnavailable, baseprog.Text("unread"))
		return
	}
	if len(reason) > 0 {
		fail(w, http.StatusConflict, strings.Join(slices.Compact(reason), "؛ "))
		return
	}
	if err := h.policy().Save(ctx, name, baseprog.Access{Private: *req.Private, Public: *req.Public}); err != nil {
		fail(w, http.StatusServiceUnavailable, baseprog.Text("not_saved"))
		return
	}
	reply(w, http.StatusOK, h.serviceAccessView(ctx, name, items, discovery))
}

func (h *Hub) baseProgCheck(w http.ResponseWriter, r *http.Request, id int64) {
	name, items, discovery, db, ok := h.ownerService(w, r, id)
	if !ok {
		return
	}
	doc, documented := baseprog.Doc(name)
	if !documented || doc.Probe == nil {
		fail(w, http.StatusBadRequest, baseprog.Text("not_probed"))
		return
	}
	// A probe of a service that is not there would leave a failure behind that
	// outlives the outage.
	view := h.serviceAccessView(r.Context(), name, items, discovery)
	if !discovery || view.Instances == 0 {
		fail(w, http.StatusConflict, view.Blocked)
		return
	}
	check := baseprog.RunProbe(r.Context(), h.cfg.BaseProg, doc, h.now())
	if err := baseprog.SaveCheck(r.Context(), db, name, check); err != nil {
		fail(w, http.StatusServiceUnavailable, baseprog.Text("check_not_saved"))
		return
	}
	reply(w, http.StatusOK, h.serviceAccessView(r.Context(), name, items, discovery))
}
