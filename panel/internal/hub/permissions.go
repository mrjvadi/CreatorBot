package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Every operator route declares the permission it needs in routePerms, and the
// gate in ServeHTTP checks it before the route runs. A route that is not in
// the table is refused for everyone, and a test walks all registered routes,
// so a new route cannot be forgotten.

const (
	// permOwner: only the people in PLATFORM_ADMINS.
	permOwner = "owner"
	// permFinanceDecide: moving or deciding money. Owners only; not grantable.
	permFinanceDecide = "finance_decide"
	// permRefund: only the people in PANEL_REFUND_ADMINS, who are owners too.
	permRefund = "refund"
)

// routePerms maps a route pattern to its permission.
var routePerms = map[string]string{}

func declare(perm string, patterns ...string) {
	for _, p := range patterns {
		routePerms[p] = perm
	}
}

func init() {
	const a, ads, arch, fin = "/api/admin", "/api/admin/ads", "/api/admin/archive", "/api/admin/finance"
	const mon = "/api/admin/monitor"
	declare(creatorv1.PermView, "GET "+a+"/stats")
	declare(creatorv1.PermUsers,
		"GET "+a+"/users", "GET "+a+"/users/{id}", "GET "+a+"/users/{id}/packages",
		"POST "+a+"/users/{id}/bots/{instance}/panel",
		"GET "+a+"/users/{id}/notes", "POST "+a+"/users/{id}/notes")
	declare(creatorv1.PermBots, "GET "+a+"/instances", "POST "+a+"/instances/{id}/slots")
	declare(creatorv1.PermFinanceView,
		"GET "+a+"/reports", "GET "+a+"/purchases", "GET "+a+"/topups", "GET "+a+"/deposits",
		"GET "+a+"/withdrawals", "GET "+a+"/withdrawals/totals", "GET "+a+"/withdrawals/counts",
		"GET "+a+"/users/{id}/statement",
		"GET "+fin+"/overview", "GET "+fin+"/ledger", "GET "+fin+"/ledger.csv", "GET "+fin+"/ledger/{id}", "GET "+fin+"/reconciliations",
		"GET "+ads+"/settlements")
	declare(permFinanceDecide,
		"POST "+a+"/topups/{id}", "POST "+a+"/withdrawals/{id}/claim", "POST "+a+"/withdrawals/{id}/decide",
		"POST "+a+"/users/{id}/credit",
		"POST "+ads+"/settlements/{sid}/release", "POST "+ads+"/settlements/{sid}/void", "POST "+ads+"/settle")
	declare(permRefund, "POST "+fin+"/ledger/{id}/refund")
	declare(creatorv1.PermAds,
		"GET "+ads+"/campaigns", "POST "+ads+"/campaigns", "GET "+ads+"/campaigns/{cid}/readiness",
		"POST "+ads+"/campaigns/{cid}/readiness", "POST "+ads+"/campaigns/{cid}/pause", "POST "+ads+"/campaigns/{cid}/delete",
		"POST "+ads+"/campaigns/{cid}/decide", "GET "+ads+"/member-pool", "GET "+a+"/member-bots", "GET "+ads+"/stats", "POST "+ads+"/categories",
		"GET "+ads+"/settings", "POST "+ads+"/settings", "POST "+a+"/instances/{id}/category",
		"GET "+ads+"/reports", "GET "+ads+"/reports/{rid}", "PUT "+ads+"/reports/{rid}/share",
		"GET "+ads+"/reports/{rid}/limits", "PUT "+ads+"/reports/{rid}/limits", "GET "+ads+"/reports/{rid}/users",
		"GET "+ads+"/report-sections", "PUT "+ads+"/report-sections",
		"GET "+ads+"/publishers", "GET "+ads+"/publishers/{chat}", "POST "+ads+"/publishers/{chat}/review",
		"POST "+ads+"/publishers/{chat}/update", "GET "+ads+"/publisher-tiers", "POST "+ads+"/publisher-tiers",
		"GET "+ads+"/bans", "POST "+ads+"/ban", "POST "+ads+"/unban", "GET "+ads+"/verify/source", "GET "+ads+"/verify/user",
		"GET "+ads+"/audit")
	declare(creatorv1.PermVersions,
		"GET "+a+"/versions", "POST "+a+"/versions/prepare", "POST "+a+"/versions/autofixes",
		"POST "+a+"/versions/{id}/state", "POST "+a+"/versions/{id}/label", "POST "+a+"/versions/{id}/delete",
		"POST "+a+"/versions/{id}/kind", "POST "+a+"/plans/{id}/version",
		"GET "+a+"/rollouts", "POST "+a+"/rollouts", "GET "+a+"/rollouts/{id}", "POST "+a+"/rollouts/{id}/pause",
		"POST "+a+"/rollouts/{id}/resume", "POST "+a+"/rollouts/{id}/abort",
		"POST "+a+"/instances/{id}/upgrade", "POST "+a+"/instances/{id}/rollback",
		"GET "+a+"/catalog", "POST "+a+"/catalog/plans", "POST "+a+"/catalog/visibility",
		"GET "+a+"/package-plans", "POST "+a+"/package-plans")
	declare(creatorv1.PermServers, "GET "+a+"/servers", "POST "+a+"/servers/{id}/placement", "GET "+a+"/edges")
	// An edge server ends customers' TLS: changing the set is the owners'.
	declare(permOwner, "POST "+a+"/edges", "POST "+a+"/edges/settings", "POST "+a+"/edges/{id}",
		"POST "+a+"/edges/{id}/join", "POST "+a+"/edges/{id}/remove")
	declare(creatorv1.PermMonitoring,
		"GET "+a+"/baseprog/services",
		"GET "+arch+"/sources", "POST "+arch+"/sources/save", "POST "+arch+"/sources/{id}/state",
		"POST "+arch+"/sources/{id}/backfill", "GET "+arch+"/stats", "GET "+arch+"/review-groups",
		"POST "+arch+"/review-groups/fix", "POST "+arch+"/review-groups/approve", "POST "+arch+"/review-groups/reject",
		"GET "+arch+"/asset-groups", "GET "+arch+"/items", "POST "+arch+"/items/{id}/retry", "POST "+arch+"/items/reprocess",
		"GET "+arch+"/reviews", "POST "+arch+"/reviews/{id}/fix", "POST "+arch+"/reviews/{id}/approve",
		"POST "+arch+"/reviews/{id}/reject", "GET "+arch+"/assets", "POST "+arch+"/assets/withdraw")
	declare(creatorv1.PermMonitoring,
		"GET "+mon+"/overview", "GET "+mon+"/errors", "GET "+mon+"/errors/{id}", "POST "+mon+"/errors/{id}/resolve",
		"GET "+mon+"/alerts", "POST "+mon+"/alerts/{id}/ack", "POST "+mon+"/alerts/{id}/mute",
		"GET "+mon+"/actions", "POST "+mon+"/services/{name}/forget", "GET "+mon+"/bots/{instance}",
		"POST "+mon+"/bots/{instance}/check", "POST "+mon+"/bots/{instance}/restart",
		"GET "+mon+"/settings", "POST "+mon+"/switches/{key}", "GET "+mon+"/recipients")
	declare(creatorv1.PermAdmins, "GET "+a+"/access/admins", "POST "+a+"/access/admins", "GET "+a+"/access/audit")

	// Keys, secrets, Telegram accounts and the platform's own bots stay with
	// the owners.
	const tg, tags = "/api/admin/tg-accounts", "/api/admin/tg-tags"
	declare(permOwner,
		"GET "+a+"/ai/models", "POST "+a+"/ai/models", "GET "+a+"/ai/settings", "POST "+a+"/ai/settings", "GET "+a+"/ai/usage",
		"PUT "+a+"/baseprog/services/{service}/offer",
		"PUT "+a+"/baseprog/services/{service}/access", "POST "+a+"/baseprog/services/{service}/check",
		"POST "+mon+"/recipients",
		"POST "+a+"/member-bots", "POST "+a+"/member-bots/{id}/test", "GET "+a+"/member-bots/{id}/removal",
		"POST "+a+"/member-bots/{id}/remove", "POST "+a+"/member-bots/{id}/suggest",
		"POST "+a+"/member-bots/{id}/roles", "POST "+a+"/member-bots/{id}/probe", "POST "+a+"/member-bots/poster",
		"GET "+a+"/services/keys", "POST "+a+"/services/keys", "POST "+a+"/services/keys/test", "DELETE "+a+"/services/keys",
		"GET "+a+"/platform-bots", "POST "+a+"/platform-bots/{bot}/history", "/platform-bots/{bot}/", agentPages+"/",
		"GET "+botTokensRoute, "POST "+botTokensRoute+"/{bot}", "POST "+botTokensRoute+"/{bot}/check", "POST "+botTokensRoute+"/{bot}/back",
		"GET "+agentPrefix+"/status", "POST "+agentPrefix+"/check", "GET "+agentPrefix+"/settings", "PUT "+agentPrefix+"/settings",
		"GET "+agentPrefix+"/models", "POST "+agentPrefix+"/try", "GET "+agentPrefix+"/people", "PUT "+agentPrefix+"/people/{id}",
		"DELETE "+agentPrefix+"/people/{id}/data", "GET "+agentPrefix+"/runs",
		"GET "+agentPrefix+"/groups", "GET "+agentPrefix+"/groups/{id}", "PUT "+agentPrefix+"/groups/{id}", "DELETE "+agentPrefix+"/groups/{id}",
		"GET "+agentPrefix+"/knowledge", "GET "+agentPrefix+"/knowledge/{id}", "PUT "+agentPrefix+"/knowledge/{id}",
		"DELETE "+agentPrefix+"/knowledge/{id}", "POST "+agentPrefix+"/knowledge/{id}/refresh",
		"GET "+agentPrefix+"/groups/{id}/requests", "DELETE "+agentPrefix+"/groups/{id}/requests/{rid}",
		"GET "+agentPrefix+"/people/{id}/requests", "DELETE "+agentPrefix+"/people/{id}/requests/{rid}",
		"GET "+agentPrefix+"/learned", "PUT "+agentPrefix+"/learned/{id}", "DELETE "+agentPrefix+"/learned/{id}", "DELETE "+agentPrefix+"/learned",
		"GET "+agentPrefix+"/providers", "POST "+agentPrefix+"/providers", "PUT "+agentPrefix+"/providers/{id}",
		"DELETE "+agentPrefix+"/providers/{id}", "POST "+agentPrefix+"/providers/{id}/test",
		"GET "+tg, "GET "+tg+"/{name}", "POST "+tg+"/{name}/test", "POST "+tg+"/{name}/remove",
		"GET "+tg+"/{name}/policy", "POST "+tg+"/{name}/policy", "GET "+tg+"/{name}/audit",
		"POST "+tg+"/login/start", "POST "+tg+"/login/phone", "POST "+tg+"/login/code", "POST "+tg+"/login/password",
		"POST "+tg+"/login/qr", "POST "+tg+"/login/cancel",
		"GET "+tags, "POST "+tags+"/save", "POST "+tags+"/accounts", "POST "+tags+"/{id}/delete", "POST "+tags+"/{id}/retry")
}

// operatorRoute reports whether a route pattern is the operator's.
func operatorRoute(pattern string) bool {
	return strings.Contains(pattern, "/api/admin/") || strings.HasPrefix(pattern, "/platform-bots/")
}

const accessTimeout = 2 * time.Second

func (h *Hub) accessAdmin() (console.AccessAdmin, bool) {
	a, ok := h.cfg.Console.(console.AccessAdmin)
	return a, ok
}

func (h *Hub) canRefund(id int64) bool {
	return h.isAdmin(id) && slices.Contains(h.cfg.RefundAdmins, id)
}

// permissions is everything a person holds now. Owners come from the
// configuration; everyone else is read from creator on each call, so a removed
// admin loses access at once. When creator cannot say, the answer is nothing.
func (h *Hub) permissions(ctx context.Context, id int64) []string {
	if h.isAdmin(id) {
		perms := append(creatorv1.PanelPermissions(), permOwner, permFinanceDecide)
		if h.canRefund(id) {
			perms = append(perms, permRefund)
		}
		return perms
	}
	store, ok := h.accessAdmin()
	if !ok || id == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, accessTimeout)
	defer cancel()
	got, err := store.PanelAccess(ctx, console.User(id))
	if err != nil {
		h.log.Warn("panel access unavailable", "user", id, "err", err)
		return nil
	}
	// Only grantable permissions count, whatever the table says.
	return slices.DeleteFunc(got.Permissions, func(p string) bool { return !creatorv1.ValidPanelPermissions([]string{p}) })
}

type operatorKey struct{}

// isOperator is what a route's own guard asks: an owner, or the person the
// gate has just let through to this route.
func (h *Hub) isOperator(r *http.Request, id int64) bool {
	passed, _ := r.Context().Value(operatorKey{}).(int64)
	return h.isAdmin(id) || id != 0 && passed == id
}

// gate runs an operator route for a person who holds its permission. A
// logged-out request goes through so the route answers it as it always did.
func (h *Hub) gate(w http.ResponseWriter, r *http.Request, pattern string) {
	id := h.user(r)
	if id == 0 {
		h.mux.ServeHTTP(w, r)
		return
	}
	perm, declared := routePerms[pattern]
	held := h.permissions(r.Context(), id)
	if !declared || !slices.Contains(held, perm) {
		if len(held) > 0 && r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.record(r, id, pattern, map[string]any{"status": http.StatusForbidden})
		}
		if !h.isAdmin(id) && len(held) == 0 {
			fail(w, http.StatusForbidden, "not a platform admin")
			return
		}
		fail(w, http.StatusForbidden, "you do not have this permission")
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), operatorKey{}, id))
	if r.Method == http.MethodGet || r.Method == http.MethodHead || loggedByItself[pattern] {
		h.mux.ServeHTTP(w, r)
		return
	}
	fields := auditFields(r)
	rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	h.mux.ServeHTTP(rec, r)
	fields["status"] = rec.status
	h.record(r, id, pattern, fields)
}

// loggedByItself names the routes that write their own, richer, audit line.
var loggedByItself = map[string]bool{
	"POST /api/admin/access/admins":              true,
	"POST /api/admin/users/{id}/notes":           true,
	"POST /api/admin/finance/ledger/{id}/refund": true,
	restartRoute: true,
}

// auditKept are the request fields the log keeps. Anything else (tokens,
// codes, passwords, keys) is never copied into it.
var auditKept = []string{"reason", "note", "amount_ton", "decision", "approve", "paused", "capacity", "role", "tags", "state", "label", "kind", "action", "enabled", "visible", "slots", "category", "hours", "chats", "allowed",
	"name", "place", "address", "sub_in", "requests_out", "draining", "base_domain", "domains_on", "image", "confirm",
	"requests_out_on", "egress_ip", "private", "public"}

const auditBodyMax = 64 << 10

// auditFields reads the kept fields of a JSON body and puts the body back.
func auditFields(r *http.Request) map[string]any {
	out := map[string]any{}
	if r.Body == nil || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return out
	}
	head, _ := io.ReadAll(io.LimitReader(r.Body, auditBodyMax))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), r.Body), r.Body}
	var body map[string]any
	if json.Unmarshal(head, &body) != nil {
		return out
	}
	for _, k := range auditKept {
		switch v := body[k].(type) {
		case string:
			out[k] = firstRunes(v, 300)
		case bool, float64:
			out[k] = v
		case []any:
			if len(v) <= 20 {
				out[k] = v
			}
		}
	}
	return out
}

func firstRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// record appends one line for an operator request. A failure is logged loudly;
// the action has already happened.
func (h *Hub) record(r *http.Request, id int64, pattern string, after map[string]any) {
	store, ok := h.accessAdmin()
	if !ok {
		return
	}
	body, _ := json.Marshal(after)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), accessTimeout)
	defer cancel()
	err := store.AddPanelAudit(ctx, creatorv1.PanelAuditEntry{
		Actor: console.User(id), Action: pattern, Target: firstRunes(r.URL.Path, 300), After: body,
	})
	if err != nil {
		h.log.Error("AUDIT LINE LOST", "actor", id, "action", pattern, "target", r.URL.Path, "after", string(body), "err", err)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// routes is the hub's mux, remembering what was registered so the permission
// table can be tested against it.
type routes struct {
	*http.ServeMux
	patterns []string
}

func (m *routes) HandleFunc(pattern string, fn func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.HandleFunc(pattern, fn)
}
