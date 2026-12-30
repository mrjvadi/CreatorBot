package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The operator's version upgrades (agentmanager/UPGRADE.md §10): which release
// every instance runs, preparing a release's migration, and rolling a release
// out in batches. Every route is behind the same admin guard and same-origin
// check as the other /api/admin routes.
//
// Who acted comes from the session, never from the body. Idempotency keys are
// derived here: a start / upgrade / rollback is one operator intent, named by
// (operator, the exact request, a nonce the page makes when its dialog opens),
// so a double click or a retry after a timeout replays on creator, while a
// later, deliberate repeat (retrying a failed instance) is a new intent with a
// new nonce. pause / resume / abort are idempotent by state and carry no key.

var (
	slugRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	versionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	idRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,95}$`)
	intentRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

	rolloutStates = map[string]bool{"running": true, "paused": true, "completed": true, "aborted": true, "stopped": true}
	rolloutKinds  = map[string]bool{"fleet": true, "single": true, "renewal": true, "rollback": true, "fix": true}
	itemStates    = map[string]bool{"pending": true, "upgrading": true, "done": true, "rolled_back": true, "failed": true, "skipped": true}
)

func (h *Hub) mountVersions(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/admin/versions", admin(h.adminVersions))
	h.mux.HandleFunc("POST /api/admin/versions/prepare", admin(h.adminVersionPrepare))
	h.mux.HandleFunc("GET /api/admin/rollouts", admin(h.adminRollouts))
	h.mux.HandleFunc("POST /api/admin/rollouts", admin(h.adminRolloutStart))
	h.mux.HandleFunc("GET /api/admin/rollouts/{id}", admin(h.adminRollout))
	h.mux.HandleFunc("POST /api/admin/rollouts/{id}/pause", admin(h.adminRolloutAct("pause")))
	h.mux.HandleFunc("POST /api/admin/rollouts/{id}/resume", admin(h.adminRolloutAct("resume")))
	h.mux.HandleFunc("POST /api/admin/rollouts/{id}/abort", admin(h.adminRolloutAct("abort")))
	h.mux.HandleFunc("POST /api/admin/instances/{id}/upgrade", admin(h.adminInstanceUpgrade))
	h.mux.HandleFunc("POST /api/admin/instances/{id}/rollback", admin(h.adminInstanceRollback))
	h.mountVersionState(admin)
}

func (h *Hub) versions(w http.ResponseWriter, f func(console.VersionAdmin) (any, error)) {
	va, ok := h.cfg.Console.(console.VersionAdmin)
	if !ok {
		fail(w, http.StatusNotImplemented, "version upgrades are not available")
		return
	}
	h.answer(w, func() (any, error) { return f(va) })
}

// intentKey is the stable idempotency key of one operator intent: the action,
// the operator, a digest of the exact request and the page's nonce.
func intentKey(action string, op int64, nonce string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return fmt.Sprintf("panel:ver:%s:%d:%s:%s", action, op, hex.EncodeToString(sum[:8]), nonce)
}

// optionalBody decodes a JSON body that may be absent.
func optionalBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Body == nil || r.ContentLength == 0 {
		return true
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err == nil && len(strings.TrimSpace(string(b))) == 0 {
		return true
	}
	r.Body = io.NopCloser(strings.NewReader(string(b)))
	return decode(w, r, v)
}

func badField(w http.ResponseWriter, reason, msg string) {
	failWith(w, http.StatusBadRequest, msg, "invalid_argument", reason)
}

func (h *Hub) adminVersions(w http.ResponseWriter, r *http.Request, _ int64) {
	p := strings.TrimSpace(r.URL.Query().Get("product"))
	if p != "" && !slugRe.MatchString(p) {
		badField(w, "bad_product", "bad product")
		return
	}
	h.versions(w, func(va console.VersionAdmin) (any, error) {
		l, err := va.AdminVersions(r.Context(), p)
		if err != nil {
			return nil, err
		}
		if l.Items == nil {
			l.Items = []creatorv1.ProductVersions{}
		}
		for i := range l.Items {
			if l.Items[i].Lines == nil {
				l.Items[i].Lines = []creatorv1.VersionLine{}
			}
		}
		return l, nil
	})
}

func (h *Hub) adminVersionPrepare(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Product string   `json:"product"`
		Version string   `json:"version"`
		Servers []string `json:"servers"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !slugRe.MatchString(body.Product) || !versionRe.MatchString(body.Version) {
		badField(w, "bad_version", "product and version are required")
		return
	}
	if len(body.Servers) > 50 {
		badField(w, "bad_servers", "too many servers")
		return
	}
	for _, s := range body.Servers {
		if !idRe.MatchString(s) {
			badField(w, "bad_servers", "bad server")
			return
		}
	}
	// A migration that has run is a no-op, so the key needs no nonce.
	key := intentKey("prepare", op, "-", body.Product, body.Version, strings.Join(body.Servers, ","))
	req := creatorv1.PrepareVersion{Key: key, Product: body.Product, Version: body.Version, Servers: body.Servers, By: operator(op)}
	h.versions(w, func(va console.VersionAdmin) (any, error) {
		p, err := va.AdminVersionPrepare(r.Context(), req)
		if err != nil {
			return nil, err
		}
		if p.Servers == nil {
			p.Servers = []creatorv1.VersionServer{}
		}
		return p, nil
	})
}

func (h *Hub) adminRollouts(w http.ResponseWriter, r *http.Request, _ int64) {
	q := r.URL.Query()
	rq := console.RolloutQuery{Product: strings.TrimSpace(q.Get("product")), Instance: strings.TrimSpace(q.Get("instance"))}
	if rq.Product != "" && !slugRe.MatchString(rq.Product) {
		badField(w, "bad_product", "bad product")
		return
	}
	if rq.Instance != "" && !idRe.MatchString(rq.Instance) {
		badField(w, "bad_instance", "bad instance")
		return
	}
	if s := strings.ToLower(strings.TrimSpace(q.Get("state"))); s != "" && s != "all" {
		if !rolloutStates[s] {
			badField(w, "bad_state", "unknown state")
			return
		}
		rq.State = creatorv1.RolloutState(s)
	}
	if k := strings.ToLower(strings.TrimSpace(q.Get("kind"))); k != "" && k != "all" {
		if !rolloutKinds[k] {
			badField(w, "bad_kind", "unknown kind")
			return
		}
		rq.Kind = creatorv1.RolloutKind(k)
	}
	rq.Limit, rq.Offset = page(r)
	if rq.Offset > maxOffset {
		rq.Offset = maxOffset
	}
	h.versions(w, func(va console.VersionAdmin) (any, error) {
		l, err := va.AdminRollouts(r.Context(), rq)
		if err != nil {
			return nil, err
		}
		if l.Items == nil {
			l.Items = []creatorv1.Rollout{}
		}
		return l, nil
	})
}

func (h *Hub) adminRollout(w http.ResponseWriter, r *http.Request, _ int64) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		badField(w, "bad_id", "bad id")
		return
	}
	iq := console.RolloutItemsQuery{Rollout: id}
	if s := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("item_state"))); s != "" && s != "all" {
		if !itemStates[s] {
			badField(w, "bad_state", "unknown state")
			return
		}
		iq.ItemState = creatorv1.ItemState(s)
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if off < 0 {
		off = 0
	}
	if off > maxOffset {
		off = maxOffset
	}
	iq.Limit, iq.Offset = limit, off
	h.versions(w, func(va console.VersionAdmin) (any, error) {
		d, err := va.AdminRollout(r.Context(), iq)
		if err != nil {
			return nil, err
		}
		if d.Items == nil {
			d.Items = []creatorv1.RolloutItem{}
		}
		return d, nil
	})
}

func (h *Hub) adminRolloutStart(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Product        string `json:"product"`
		FromVersion    string `json:"from_version"`
		ToVersion      string `json:"to_version"`
		BatchSize      int    `json:"batch_size"`
		IncludeGrace   bool   `json:"include_grace"`
		AllowDowngrade bool   `json:"allow_downgrade"`
		Intent         string `json:"intent"`
	}
	if !decode(w, r, &body) {
		return
	}
	switch {
	case !slugRe.MatchString(body.Product):
		badField(w, "bad_product", "bad product")
		return
	case !versionRe.MatchString(body.ToVersion) || (body.FromVersion != "" && !versionRe.MatchString(body.FromVersion)):
		badField(w, "bad_version", "bad version")
		return
	case body.FromVersion != "" && body.FromVersion == body.ToVersion:
		badField(w, "same_version", "from and to are the same release")
		return
	case body.BatchSize < 0 || body.BatchSize > creatorv1.MaxRolloutBatch:
		badField(w, "bad_batch", "batch size must be 1 to "+strconv.Itoa(creatorv1.MaxRolloutBatch))
		return
	case !intentRe.MatchString(body.Intent):
		badField(w, "bad_intent", "intent is required")
		return
	}
	if body.BatchSize == 0 {
		body.BatchSize = 1
	}
	req := creatorv1.StartRollout{
		Key:     intentKey("start", op, body.Intent, body.Product, body.FromVersion, body.ToVersion, strconv.Itoa(body.BatchSize), strconv.FormatBool(body.IncludeGrace), strconv.FormatBool(body.AllowDowngrade)),
		Product: body.Product, FromVersion: body.FromVersion, ToVersion: body.ToVersion, BatchSize: body.BatchSize,
		IncludeGrace: body.IncludeGrace, AllowDowngrade: body.AllowDowngrade, By: operator(op),
	}
	h.versions(w, func(va console.VersionAdmin) (any, error) { return va.AdminRolloutStart(r.Context(), req) })
}

func (h *Hub) adminRolloutAct(action string) func(http.ResponseWriter, *http.Request, int64) {
	return func(w http.ResponseWriter, r *http.Request, op int64) {
		id := r.PathValue("id")
		if !idRe.MatchString(id) {
			badField(w, "bad_id", "bad id")
			return
		}
		var body struct {
			Note string `json:"note"`
		}
		if !optionalBody(w, r, &body) {
			return
		}
		note := strings.TrimSpace(body.Note)
		if utf8.RuneCountInString(note) > 200 {
			badField(w, "bad_note", "the note is too long (200 characters at most)")
			return
		}
		req := creatorv1.RolloutAction{Rollout: id, By: operator(op), Note: note}
		h.versions(w, func(va console.VersionAdmin) (any, error) {
			switch action {
			case "pause":
				return va.AdminRolloutPause(r.Context(), req)
			case "resume":
				return va.AdminRolloutResume(r.Context(), req)
			default:
				return va.AdminRolloutAbort(r.Context(), req)
			}
		})
	}
}

func (h *Hub) adminInstanceUpgrade(w http.ResponseWriter, r *http.Request, op int64) {
	inst := r.PathValue("id")
	if !idRe.MatchString(inst) {
		badField(w, "bad_id", "bad id")
		return
	}
	var body struct {
		ToVersion      string `json:"to_version"`
		AllowDowngrade bool   `json:"allow_downgrade"`
		Intent         string `json:"intent"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !versionRe.MatchString(body.ToVersion) {
		badField(w, "bad_version", "bad version")
		return
	}
	if !intentRe.MatchString(body.Intent) {
		badField(w, "bad_intent", "intent is required")
		return
	}
	req := creatorv1.UpgradeInstance{
		Key:      intentKey("upgrade", op, body.Intent, inst, body.ToVersion, strconv.FormatBool(body.AllowDowngrade)),
		Instance: inst, ToVersion: body.ToVersion, AllowDowngrade: body.AllowDowngrade, By: operator(op),
	}
	h.versions(w, func(va console.VersionAdmin) (any, error) { return va.AdminInstanceUpgrade(r.Context(), req) })
}

func (h *Hub) adminInstanceRollback(w http.ResponseWriter, r *http.Request, op int64) {
	inst := r.PathValue("id")
	if !idRe.MatchString(inst) {
		badField(w, "bad_id", "bad id")
		return
	}
	var body struct {
		Intent string `json:"intent"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !intentRe.MatchString(body.Intent) {
		badField(w, "bad_intent", "intent is required")
		return
	}
	req := creatorv1.RollbackInstance{Key: intentKey("rollback", op, body.Intent, inst), Instance: inst, By: operator(op)}
	h.versions(w, func(va console.VersionAdmin) (any, error) { return va.AdminInstanceRollback(r.Context(), req) })
}
