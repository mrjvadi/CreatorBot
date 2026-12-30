package hub

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Which releases customers see: set the state (dev / released / withdrawn),
// rename, delete-or-withdraw, and move a plan to another release. Operator
// only, like every /api/admin route; who acted is the session's operator and
// the idempotency key is derived from (operator, request, the page's nonce).

func (h *Hub) mountVersionState(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("POST /api/admin/versions/{id}/state", admin(h.adminVersionState))
	h.mux.HandleFunc("POST /api/admin/versions/{id}/label", admin(h.adminVersionLabel))
	h.mux.HandleFunc("POST /api/admin/versions/{id}/delete", admin(h.adminVersionDelete))
	h.mux.HandleFunc("POST /api/admin/plans/{id}/version", admin(h.adminPlanVersion))
	h.mux.HandleFunc("POST /api/admin/versions/{id}/kind", admin(h.adminVersionKind))
	h.mux.HandleFunc("POST /api/admin/versions/autofixes", admin(h.adminAutoFixes))
}

func (h *Hub) versionState(w http.ResponseWriter, f func(console.VersionStateAdmin) (any, error)) {
	va, ok := h.cfg.Console.(console.VersionStateAdmin)
	if !ok {
		fail(w, http.StatusNotImplemented, "version management is not available")
		return
	}
	h.answer(w, func() (any, error) { return f(va) })
}

// idAndIntent reads the path id and the body's intent nonce, answering 400 on
// either being bad.
func idAndIntent(w http.ResponseWriter, r *http.Request, body any, intent func() string) (string, bool) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		badField(w, "bad_id", "bad id")
		return "", false
	}
	if !decode(w, r, body) {
		return "", false
	}
	if !intentRe.MatchString(intent()) {
		badField(w, "bad_intent", "intent is required")
		return "", false
	}
	return id, true
}

func tooLong(s string) bool { return utf8.RuneCountInString(s) > creatorv1.MaxWithdrawReason }

func (h *Hub) adminVersionState(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		State  creatorv1.VersionState `json:"state"`
		Reason string                 `json:"reason"`
		Intent string                 `json:"intent"`
	}
	id, ok := idAndIntent(w, r, &body, func() string { return body.Intent })
	if !ok {
		return
	}
	body.Reason = strings.TrimSpace(body.Reason)
	switch {
	case !body.State.Valid():
		badField(w, "bad_state", "unknown state")
		return
	case body.State == creatorv1.VersionWithdrawn && body.Reason == "":
		badField(w, "reason_required", "a withdrawal needs a reason")
		return
	case tooLong(body.Reason):
		badField(w, "bad_note", "the reason is too long (200 characters at most)")
		return
	}
	req := creatorv1.SetVersionState{Key: intentKey("vstate", op, body.Intent, id, string(body.State), body.Reason),
		VersionID: id, State: body.State, Reason: body.Reason, By: operator(op)}
	h.versionState(w, func(va console.VersionStateAdmin) (any, error) { return va.AdminVersionState(r.Context(), req) })
}

func (h *Hub) adminVersionLabel(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Label  string `json:"label"`
		Intent string `json:"intent"`
	}
	id, ok := idAndIntent(w, r, &body, func() string { return body.Intent })
	if !ok {
		return
	}
	body.Label = strings.TrimSpace(body.Label)
	if !creatorv1.ValidLabel(body.Label) {
		badField(w, "bad_label", "the name must look like 1.2.3")
		return
	}
	req := creatorv1.SetVersionLabel{Key: intentKey("vlabel", op, body.Intent, id, body.Label), VersionID: id, Label: body.Label, By: operator(op)}
	h.versionState(w, func(va console.VersionStateAdmin) (any, error) { return va.AdminVersionLabel(r.Context(), req) })
}

func (h *Hub) adminVersionDelete(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Reason string `json:"reason"`
		Intent string `json:"intent"`
	}
	id, ok := idAndIntent(w, r, &body, func() string { return body.Intent })
	if !ok {
		return
	}
	body.Reason = strings.TrimSpace(body.Reason)
	if tooLong(body.Reason) {
		badField(w, "bad_note", "the reason is too long (200 characters at most)")
		return
	}
	req := creatorv1.DeleteVersion{Key: intentKey("vdelete", op, body.Intent, id, body.Reason), VersionID: id, Reason: body.Reason, By: operator(op)}
	h.versionState(w, func(va console.VersionStateAdmin) (any, error) { return va.AdminVersionDelete(r.Context(), req) })
}

func (h *Hub) adminPlanVersion(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		VersionID string `json:"version_id"`
		Intent    string `json:"intent"`
	}
	id, ok := idAndIntent(w, r, &body, func() string { return body.Intent })
	if !ok {
		return
	}
	if !idRe.MatchString(body.VersionID) {
		badField(w, "bad_version", "bad version")
		return
	}
	req := creatorv1.MovePlanVersion{Key: intentKey("pversion", op, body.Intent, id, body.VersionID), PlanID: id, VersionID: body.VersionID, By: operator(op)}
	h.versionState(w, func(va console.VersionStateAdmin) (any, error) { return va.AdminPlanVersion(r.Context(), req) })
}

func (h *Hub) adminVersionKind(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Kind   creatorv1.VersionKind `json:"kind"`
		Intent string                `json:"intent"`
	}
	id, ok := idAndIntent(w, r, &body, func() string { return body.Intent })
	if !ok {
		return
	}
	switch body.Kind {
	case creatorv1.KindFeature, creatorv1.KindFix, creatorv1.KindSecurity:
	default:
		badField(w, "bad_kind", "unknown kind")
		return
	}
	req := creatorv1.SetVersionKind{Key: intentKey("vkind", op, body.Intent, id, string(body.Kind)),
		VersionID: id, Kind: body.Kind, By: operator(op)}
	h.versionState(w, func(va console.VersionStateAdmin) (any, error) { return va.AdminVersionKind(r.Context(), req) })
}

func (h *Hub) adminAutoFixes(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Product string `json:"product"`
		Enabled *bool  `json:"enabled"`
		Intent  string `json:"intent"`
	}
	if !decode(w, r, &body) {
		return
	}
	switch {
	case !slugRe.MatchString(body.Product):
		badField(w, "bad_product", "bad product")
		return
	case body.Enabled == nil:
		badField(w, "bad_state", "enabled is required")
		return
	case !intentRe.MatchString(body.Intent):
		badField(w, "bad_intent", "intent is required")
		return
	}
	req := creatorv1.SetAutoFixes{Key: intentKey("autofix", op, body.Intent, body.Product, strconv.FormatBool(*body.Enabled)),
		Product: body.Product, Enabled: *body.Enabled, By: operator(op)}
	h.versionState(w, func(va console.VersionStateAdmin) (any, error) { return va.AdminAutoFixes(r.Context(), req) })
}
