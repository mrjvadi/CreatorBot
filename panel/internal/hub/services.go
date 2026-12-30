package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/panel/internal/baseprog"
)

// The guide: every service, its endpoints in full, and the keys a bot text may
// use. The catalogue (baseprog/registry) is the source; discovery only says
// whether a service is up and lists services nobody has documented yet.

type serviceSummary struct {
	Name              string   `json:"name"`
	Title             string   `json:"title"`
	Description       string   `json:"description"`
	State             string   `json:"state"`
	Documented        bool     `json:"documented"`
	Endpoints         []string `json:"endpoints"`
	KeysCount         int      `json:"keys_count"`
	RequestsPerMinute int64    `json:"requests_per_minute"`
	// PrivateOnly is told to an admin: customers do not see this service.
	PrivateOnly bool `json:"private_only,omitempty"`
}

type serviceDetail struct {
	serviceSummary
	EndpointDocs []baseprog.Endpoint `json:"endpoints"`
	Keys         []baseprog.KeyInfo  `json:"keys"`
	KeysTotal    int                 `json:"keys_total"`
	KeysNext     *int                `json:"keys_next"`
}

// MarshalJSON flattens serviceSummary and lets "endpoints" be the full docs.
func (d serviceDetail) MarshalJSON() ([]byte, error) {
	type out struct {
		Name              string              `json:"name"`
		Title             string              `json:"title"`
		Description       string              `json:"description"`
		State             string              `json:"state"`
		Documented        bool                `json:"documented"`
		RequestsPerMinute int64               `json:"requests_per_minute"`
		PrivateOnly       bool                `json:"private_only,omitempty"`
		Endpoints         []baseprog.Endpoint `json:"endpoints"`
		Keys              []baseprog.KeyInfo  `json:"keys"`
		KeysTotal         int                 `json:"keys_total"`
		KeysNext          *int                `json:"keys_next"`
	}
	return json.Marshal(out{d.Name, d.Title, d.Description, d.State, d.Documented, d.RequestsPerMinute, d.PrivateOnly,
		baseprog.NonNil(d.EndpointDocs), baseprog.NonNil(d.Keys), d.KeysTotal, d.KeysNext})
}

const keysPageSize = 20

func (h *Hub) apiBase() string {
	if h.cfg.PublicAPIBase != "" {
		return strings.TrimRight(h.cfg.PublicAPIBase, "/")
	}
	return strings.TrimRight(h.cfg.PublicURL, "/") + "/api/v1"
}

// discovered returns the services announced on the baseProg bus, cached for
// fifteen seconds so the guide does not broadcast on every page view.
func (h *Hub) discovered(ctx context.Context) ([]baseprog.Service, bool) {
	if h.cfg.BaseProgDiscovery == nil {
		return nil, false
	}
	h.discMu.Lock()
	if h.discOK && h.now().Sub(h.discAt) < 15*time.Second {
		items := h.discItems
		h.discMu.Unlock()
		return items, true
	}
	h.discMu.Unlock()
	items, err := h.cfg.BaseProgDiscovery(ctx)
	if err != nil {
		return nil, false
	}
	h.discMu.Lock()
	h.discItems, h.discAt, h.discOK = items, h.now(), true
	h.discMu.Unlock()
	return items, true
}

func serviceState(items []baseprog.Service, ok bool, name string) string {
	if !ok {
		return "unknown"
	}
	for _, s := range items {
		if s.Name == name && s.Instances > 0 {
			return "available"
		}
	}
	return "unavailable"
}

func endpointNames(subjects []string) []string {
	out := make([]string, 0, len(subjects))
	for _, s := range subjects {
		if i := strings.LastIndexByte(s, '.'); i >= 0 {
			out = append(out, s[i+1:])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// summaries lists the services this kind of viewer may see.
func (h *Hub) summaries(ctx context.Context, admin bool) []serviceSummary {
	items, ok := h.discovered(ctx)
	out := make([]serviceSummary, 0, len(baseprog.Catalogue()))
	seen := map[string]bool{}
	for _, d := range baseprog.Catalogue() {
		seen[d.Name] = true
		names := make([]string, 0, len(d.Endpoints))
		for _, e := range d.Endpoints {
			names = append(names, e.Name)
		}
		out = append(out, serviceSummary{Name: d.Name, Title: d.Title, Description: d.Description, Documented: true,
			State: serviceState(items, ok, d.Name), Endpoints: baseprog.NonNil(names)})
	}
	extra := []baseprog.Service{}
	for _, s := range items {
		if !seen[s.Name] && baseprog.ValidName(s.Name) {
			seen[s.Name] = true
			extra = append(extra, s)
		}
	}
	slices.SortFunc(extra, func(a, b baseprog.Service) int { return strings.Compare(a.Name, b.Name) })
	for _, s := range extra {
		desc := s.Description
		if desc == "" {
			desc = "هنوز مستندی برای این سرویس نوشته نشده است."
		}
		out = append(out, serviceSummary{Name: s.Name, Title: s.Name, Description: desc, State: serviceState(items, ok, s.Name),
			Endpoints: endpointNames(s.Endpoints)})
	}
	return h.visibleTo(ctx, out, admin)
}

// visibleTo drops the services a viewer may not see and fills in the rest.
func (h *Hub) visibleTo(ctx context.Context, all []serviceSummary, admin bool) []serviceSummary {
	out := make([]serviceSummary, 0, len(all))
	for _, s := range all {
		access, _ := h.policy().Read(ctx, s.Name)
		if !access.Allows(admin) {
			continue
		}
		s.PrivateOnly = !access.Public
		s.KeysCount = h.cfg.ServiceKeys.KeyCount(ctx, s.Name)
		s.RequestsPerMinute = h.perMinute(ctx, s.Name)
		out = append(out, s)
	}
	return out
}

func (h *Hub) servicesList(w http.ResponseWriter, r *http.Request, id int64) {
	reply(w, http.StatusOK, map[string]any{
		"services": h.summaries(r.Context(), h.isAdmin(id)),
		"api_base": h.apiBase(),
		"limits": map[string]any{
			"requests_per_minute": defaultPerMinute, "requests_per_day": perUserPerDay, "max_tokens": maxTokensPerUser,
			"max_body_bytes": baseprog.MaxBodyBytes, "max_reply_bytes": baseprog.MaxReplyBytes,
			"timeout_seconds": int(baseprog.CallTimeout / time.Second),
		},
		"tokens_enabled": h.tokensEnabled(),
	})
}

func (h *Hub) tokensEnabled() bool {
	_, ok := h.tokens()
	return ok && h.cfg.BaseProg != nil
}

func (h *Hub) keyPage(ctx context.Context, service, q string, offset, limit int, admin bool) ([]baseprog.KeyInfo, int, *int) {
	all := h.cfg.ServiceKeys.KeysFor(ctx, service, q)
	total := len(all)
	if offset < 0 || offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	// A service with no keys (or an offset past the end) must still answer with
	// a list: slices.Clone of an empty slice is nil, which JSON writes as null.
	page := baseprog.NonNil(slices.Clone(all[offset:end]))
	names := make([]string, len(page))
	for i, k := range page {
		names[i] = k.Key
	}
	values := h.cfg.ServiceKeys.Preview(ctx, names, admin)
	for i := range page {
		page[i].Value = values[page[i].Key]
	}
	var next *int
	if end < total {
		next = &end
	}
	return page, total, next
}

func (h *Hub) serviceDetail(w http.ResponseWriter, r *http.Request, id int64) {
	ctx := r.Context()
	name := r.PathValue("name")
	var sum *serviceSummary
	for _, s := range h.summaries(ctx, h.isAdmin(id)) {
		if s.Name == name {
			s := s
			sum = &s
		}
	}
	if sum == nil {
		fail(w, http.StatusNotFound, "سرویس پیدا نشد")
		return
	}
	d := serviceDetail{serviceSummary: *sum}
	if eps, ok := baseprog.DocEndpoints(name); ok {
		// Copies with empty lists where the catalogue holds nil (currency.symbols
		// has no parameters); the shared catalogue is never modified.
		d.EndpointDocs = eps
	} else {
		d.EndpointDocs = make([]baseprog.Endpoint, 0, len(sum.Endpoints))
		for _, e := range sum.Endpoints {
			d.EndpointDocs = append(d.EndpointDocs, baseprog.Endpoint{Service: name, Name: e, Method: "GET", Title: e,
				Summary: "هنوز مستندی ندارد", Params: []baseprog.Param{}, SampleReply: json.RawMessage("null"),
				Errors: []baseprog.ErrorDoc{}})
		}
	}
	d.Keys, d.KeysTotal, d.KeysNext = h.keyPage(ctx, name, "", 0, keysPageSize, h.isAdmin(id))
	reply(w, http.StatusOK, d)
}

func (h *Hub) serviceKeys(w http.ResponseWriter, r *http.Request, id int64) {
	name := r.PathValue("name")
	found := false
	for _, s := range h.summaries(r.Context(), h.isAdmin(id)) {
		found = found || s.Name == name
	}
	if !found {
		fail(w, http.StatusNotFound, "سرویس پیدا نشد")
		return
	}
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		limit = keysPageSize
	}
	if limit > 50 {
		limit = 50
	}
	if len(q.Get("q")) > 64 {
		fail(w, http.StatusBadRequest, "عبارت جست‌وجو بیش از حد طولانی است")
		return
	}
	keys, total, next := h.keyPage(r.Context(), name, q.Get("q"), offset, limit, h.isAdmin(id))
	reply(w, http.StatusOK, map[string]any{"keys": keys, "total": total, "next": next})
}

// mountServices registers the guide, the tokens, the operator's keys and the
// public API. needAdmin is the same wrapper the console uses for /api/admin.
func (h *Hub) mountServices() {
	admin := func(fn func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return h.needSession(func(w http.ResponseWriter, r *http.Request, id int64) {
			if !h.isOperator(r, id) {
				fail(w, http.StatusForbidden, "not a platform admin")
				return
			}
			fn(w, r, id)
		})
	}
	h.mux.HandleFunc("GET /api/services", h.needSession(h.servicesList))
	h.mux.HandleFunc("GET /api/services/{name}", h.needSession(h.serviceDetail))
	h.mux.HandleFunc("GET /api/services/{name}/keys", h.needSession(h.serviceKeys))
	h.mux.HandleFunc("GET /api/tokens", h.needSession(h.listTokens))
	h.mux.HandleFunc("POST /api/tokens", h.needSession(h.createToken))
	h.mux.HandleFunc("DELETE /api/tokens/{id}", h.needSession(h.deleteToken))
	h.mux.HandleFunc("GET /api/admin/services/keys", admin(h.adminKeys))
	h.mux.HandleFunc("POST /api/admin/services/keys", admin(h.adminKeySave))
	h.mux.HandleFunc("POST /api/admin/services/keys/test", admin(h.adminKeyTest))
	h.mux.HandleFunc("DELETE /api/admin/services/keys", admin(h.adminKeyDelete))

	h.mux.HandleFunc("/api/v1/{service}/{endpoint}", h.publicAPI)
	h.mux.HandleFunc("/api/v1/", h.apiNotFound)
}
