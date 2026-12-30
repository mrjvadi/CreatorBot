package bottext

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/ratelimit"
)

const (
	previewsPerMinute = 60
	writesPerMinute   = 20
	limitedAdmins     = 1000
)

// AuditEntry is one key an admin changed.
type AuditEntry struct {
	Key      string
	Old, New Override
}

// Access is what the product supplies to serve the API. All are required.
type Access struct {
	// Can says whether the request's admin has the settings permission.
	Can func(*http.Request) bool
	// Actor is that admin's Telegram id.
	Actor func(*http.Request) int64
	// Audit writes the change into the product's audit log.
	Audit func(ctx context.Context, actor int64, entries []AuditEntry)
}

type api struct {
	book             *Book
	access           Access
	previews, writes *ratelimit.Limiter
}

// Routes mounts /api/texts on a product panel. The mux must sit behind the
// panel's gate; every answer is no-store.
func (b *Book) Routes(mux *http.ServeMux, a Access) error {
	if a.Can == nil || a.Actor == nil || a.Audit == nil {
		return fmt.Errorf("bottext: Can, Actor and Audit are required")
	}
	h := &api{book: b, access: a,
		previews: ratelimit.New(previewsPerMinute/60.0, previewsPerMinute, limitedAdmins, b.now),
		writes:   ratelimit.New(writesPerMinute/60.0, writesPerMinute, limitedAdmins, b.now)}
	handle := func(pattern string, limit *ratelimit.Limiter, f http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if !panelapi.Require(w, a.Can(r)) {
				return
			}
			if limit != nil && !limit.Allow(strconv.FormatInt(a.Actor(r), 10)) {
				panelapi.Fail(w, http.StatusTooManyRequests, "too_many")
				return
			}
			f(w, r)
		})
	}
	handle("GET /api/texts", nil, h.list)
	handle("PUT /api/texts", h.writes, h.save)
	handle("DELETE /api/texts/{key}", h.writes, h.reset)
	handle("POST /api/texts/preview", h.previews, h.preview)
	handle("GET /api/texts/{key}/history", nil, h.history)
	handle("POST /api/texts/{key}/restore", h.writes, h.restore)
	return nil
}

// fail answers without the text of an internal error.
func (h *api) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrVersion) {
		panelapi.Fail(w, http.StatusConflict, "changed")
		return
	}
	h.book.log.Error("bot texts request failed", "err", err)
	panelapi.Fail(w, http.StatusInternalServerError, "failed")
}

// in is the page a request names, the bot's language when it names none.
func (h *api) in(w http.ResponseWriter, r *http.Request, code string) (*page, bool) {
	if code == "" {
		return h.book.in(h.book.code(r.Context())), true
	}
	if !slices.ContainsFunc(h.book.offered, func(l lang.Lang) bool { return l.Code == code }) {
		panelapi.Fail(w, http.StatusBadRequest, "unknown_lang")
		return nil, false
	}
	return h.book.in(code), true
}

func (h *api) answer(w http.ResponseWriter, r *http.Request, p *page, s Snapshot) {
	failures, err := h.book.store.Failures(r.Context())
	if err != nil {
		h.book.log.Warn("bot text failures could not be read", "err", err)
	}
	v := h.book.demo(r.Context(), p.view(s, failures, r.URL.Query().Get("ui")))
	v.BotLang = h.book.code(r.Context())
	v.OwnOn = h.book.ownOn(r.Context())
	v.Emoji = h.book.emoji != nil && h.book.emoji(r.Context())
	for i := range v.Buttons {
		v.Buttons[i].Off = h.book.visible != nil && !h.book.visible(r.Context(), v.Buttons[i].Key)
	}
	panelapi.Reply(w, http.StatusOK, v)
}

func (h *api) list(w http.ResponseWriter, r *http.Request) {
	p, ok := h.in(w, r, r.URL.Query().Get("lang"))
	if !ok {
		return
	}
	s, err := h.book.store.Load(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	h.answer(w, r, p, s)
}

type change struct {
	Key    string  `json:"key"`
	Value  *string `json:"value"`
	Hidden bool    `json:"hidden"`
}

func (h *api) save(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version int64    `json:"version"`
		Changes []change `json:"changes"`
		Lang    string   `json:"lang"`
	}
	if !panelapi.Decode(w, r, &body) {
		return
	}
	changes := map[string]Override{}
	for _, c := range body.Changes {
		changes[c.Key] = Override{Value: c.Value, Hidden: c.Hidden}
	}
	if p, ok := h.in(w, r, body.Lang); ok {
		h.write(w, r, p, body.Version, changes)
	}
}

func (h *api) reset(w http.ResponseWriter, r *http.Request) {
	version, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil {
		panelapi.Fail(w, http.StatusBadRequest, "bad_version")
		return
	}
	if p, ok := h.in(w, r, r.URL.Query().Get("lang")); ok {
		h.write(w, r, p, version, map[string]Override{r.PathValue("key"): {}})
	}
}

// write is the one way a change reaches the store: validated, at the version
// the admin read, and audited.
func (h *api) write(w http.ResponseWriter, r *http.Request, p *page, version int64, changes map[string]Override) {
	ctx := r.Context()
	current, err := h.book.store.Load(ctx)
	if err == nil && current.Version != version {
		err = ErrVersion
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	stored, problems := p.apply(current.Overrides, changes)
	if len(problems) > 0 {
		panelapi.Reply(w, http.StatusBadRequest, map[string]any{"error": problems[0].Code, "key": problems[0].Key, "problems": problems})
		return
	}
	actor := h.access.Actor(r)
	rows := make(map[string]Override, len(stored))
	for key, o := range stored {
		rows[rowKey(p.code, key)] = o
	}
	saved, err := h.book.store.Save(ctx, actor, version, rows)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.book.remember(saved, h.book.now())
	entries := make([]AuditEntry, 0, len(rows))
	for key, o := range rows {
		entries = append(entries, AuditEntry{Key: key, Old: current.Overrides[key], New: o})
	}
	// The change is saved: the record of it must not be lost with the request.
	h.access.Audit(context.WithoutCancel(ctx), actor, entries)
	h.answer(w, r, p, saved)
}

func (h *api) preview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Drafts []change `json:"drafts"`
		Preset string   `json:"preset"`
		Lang   string   `json:"lang"`
	}
	if !panelapi.Decode(w, r, &body) {
		return
	}
	p, ok := h.in(w, r, body.Lang)
	if !ok {
		return
	}
	s, err := h.book.store.Load(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	drafts := map[string]Override{}
	for _, c := range body.Drafts {
		drafts[c.Key] = Override{Value: c.Value, Hidden: c.Hidden}
	}
	panelapi.Reply(w, http.StatusOK, p.preview(s.Overrides, drafts, body.Preset))
}

// declares reports a key the page edits: declared, or of a keyboard.
func (p *page) declares(key string) bool {
	_, text := p.texts[key]
	_, button := p.buttons[key]
	prefix, name, keyboard := splitKeyboardKey(key)
	switch {
	case text || button:
		return true
	case !keyboard:
		return false
	case prefix == layoutPrefix:
		_, ok := p.screens[name]
		return ok
	case prefix == stylePrefix, prefix == iconPrefix:
		_, ok := p.buttons[name]
		return ok
	}
	return ownIDRE.MatchString(name)
}

// known answers 404 for a key the page does not edit.
func (h *api) known(w http.ResponseWriter, key string) bool {
	ok := h.book.declares(key)
	if !ok {
		panelapi.Fail(w, http.StatusNotFound, CodeUnknownKey)
	}
	return ok
}

func (h *api) history(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	p, ok := h.in(w, r, r.URL.Query().Get("lang"))
	if !ok || !h.known(w, key) {
		return
	}
	revs, err := h.book.store.History(r.Context(), rowKey(p.code, key))
	if err != nil {
		h.fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": panelapi.List(revs)})
}

// restore saves an earlier revision again, through the same checks as any save.
func (h *api) restore(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version  int64  `json:"version"`
		Revision int64  `json:"revision"`
		Lang     string `json:"lang"`
	}
	key := r.PathValue("key")
	if !h.known(w, key) || !panelapi.Decode(w, r, &body) {
		return
	}
	p, ok := h.in(w, r, body.Lang)
	if !ok {
		return
	}
	revs, err := h.book.store.History(r.Context(), rowKey(p.code, key))
	if err != nil {
		h.fail(w, err)
		return
	}
	for _, rev := range revs {
		if rev.ID == body.Revision {
			h.write(w, r, p, body.Version, map[string]Override{key: rev.Override})
			return
		}
	}
	panelapi.Fail(w, http.StatusNotFound, "no_revision")
}
