package emojilib

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/ratelimit"
)

// Whether the bot can show a custom emoji in a kind of chat.
const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown" // never claimed, only probed
)

// Places says where this bot's custom emoji are known to arrive: groups also
// stands for private chats (both need the owner's Premium), channels need a
// Fragment username.
type Places struct {
	Groups   string `json:"groups"`
	Channels string `json:"channels"`
}

// Access is what the product supplies to serve the API.
type Access struct {
	// Can says whether the request's admin may use the texts and banners.
	Can func(*http.Request) bool
	// Actor is that admin's Telegram id.
	Actor func(*http.Request) int64
	// Places is what was probed; nil: nothing is known.
	Places func(*http.Request) Places
}

const (
	searchesPerMinute = 30
	writesPerMinute   = 30
	filesPerMinute    = 1200 // a grid asks for hundreds of pictures
	limitedAdmins     = 1000
)

type api struct {
	lib    *Library
	access Access
}

// Routes mounts /api/emoji on a product panel. The mux must sit behind the
// panel's gate. A nil library mounts nothing.
func (l *Library) Routes(mux *http.ServeMux, a Access) error {
	if l == nil {
		return nil
	}
	if a.Can == nil || a.Actor == nil {
		return fmt.Errorf("emojilib: Can and Actor are required")
	}
	h := &api{lib: l, access: a}
	limit := func(perMinute int) *ratelimit.Limiter {
		return ratelimit.New(float64(perMinute)/60, perMinute, limitedAdmins, l.Now)
	}
	searches, writes, files := limit(searchesPerMinute), limit(writesPerMinute), limit(filesPerMinute)
	handle := func(pattern string, lim *ratelimit.Limiter, f http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if !panelapi.Require(w, a.Can(r)) {
				return
			}
			if lim != nil && !lim.Allow(strconv.FormatInt(a.Actor(r), 10)) {
				panelapi.Fail(w, http.StatusTooManyRequests, "too_many")
				return
			}
			f(w, r)
		})
	}
	handle("GET /api/emoji", nil, h.list)
	handle("GET /api/emoji/search", searches, h.switched(h.search))
	handle("GET /api/emoji/set", searches, h.switched(h.set))
	handle("POST /api/emoji/sets", writes, h.switched(h.addSet))
	handle("POST /api/emoji/keep", writes, h.switched(h.keep))
	handle("DELETE /api/emoji/{id}", writes, h.remove)
	handle("GET /api/emoji/kinds", files, h.kinds)
	handle("GET /api/emoji/file/{id}", files, h.file)
	return nil
}

func (h *api) switched(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.lib.Enabled(r.Context()) {
			panelapi.Fail(w, http.StatusForbidden, "feature_off")
			return
		}
		next(w, r)
	}
}

// fail answers with a short code the panel translates.
func (h *api) fail(w http.ResponseWriter, err error) {
	codes := []struct {
		err    error
		status int
		code   string
	}{
		{ErrNotFound, http.StatusNotFound, "emoji_not_found"},
		{ErrBadLink, http.StatusBadRequest, "bad_link"},
		{ErrNotEmoji, http.StatusBadRequest, "not_emoji_set"},
		{ErrFull, http.StatusConflict, "library_full"},
		{ErrKind, http.StatusUnsupportedMediaType, "bad_file"},
		{ErrTooLarge, http.StatusUnsupportedMediaType, "bad_file"},
		{ErrSearchOff, http.StatusConflict, "search_off"},
		{ErrLimited, http.StatusTooManyRequests, "too_many"},
	}
	for _, c := range codes {
		if errors.Is(err, c.err) {
			panelapi.Fail(w, c.status, c.code)
			return
		}
	}
	h.lib.Log.Warn("emoji request failed", "err", err)
	panelapi.Fail(w, http.StatusBadGateway, "failed")
}

type view struct {
	On     bool    `json:"on"`
	Items  []Emoji `json:"items"`
	Places Places  `json:"places"`
}

func (h *api) list(w http.ResponseWriter, r *http.Request) {
	items, err := h.lib.Store.List(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	places := Places{Groups: Unknown, Channels: Unknown}
	if h.access.Places != nil {
		places = h.access.Places(r)
	}
	panelapi.Reply(w, http.StatusOK, view{On: h.lib.Enabled(r.Context()), Items: panelapi.List(items), Places: places})
}

type setView struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Count int    `json:"count"`
	Cover string `json:"cover"`
}

type searchView struct {
	Sets  []setView `json:"sets"`
	Emoji []Emoji   `json:"emoji"`
}

func (h *api) search(w http.ResponseWriter, r *http.Request) {
	if h.lib.Search == nil {
		h.fail(w, ErrSearchOff)
		return
	}
	kind, q := kindOf(r.URL.Query().Get("q"))
	if len([]rune(q)) > 64 {
		panelapi.Fail(w, http.StatusBadRequest, "invalid")
		return
	}
	got, err := h.lib.Search.Search(r.Context(), kind, q)
	if err != nil {
		h.fail(w, err)
		return
	}
	emoji, err := h.lib.Describe(r.Context(), validIDs(got.IDs))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := searchView{Sets: []setView{}, Emoji: emoji}
	for _, s := range got.Sets {
		if setNameRE.MatchString(s.Name) {
			v := setView{Name: s.Name, Title: strings.TrimSpace(s.Title), Count: s.Count}
			if ValidID(s.Cover) {
				v.Cover = s.Cover
			}
			out.Sets = append(out.Sets, v)
		}
	}
	panelapi.Reply(w, http.StatusOK, out)
}

func validIDs(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if ValidID(id) && len(out) < 200 {
			out = append(out, id)
		}
	}
	return out
}

func (h *api) set(w http.ResponseWriter, r *http.Request) {
	title, list, err := h.lib.Set(r.Context(), r.URL.Query().Get("name"))
	if err != nil {
		h.fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"title": title, "emoji": panelapi.List(list)})
}

func (h *api) addSet(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Link string `json:"link"`
	}
	if !panelapi.Decode(w, r, &in) {
		return
	}
	title, added, err := h.lib.AddSet(r.Context(), h.access.Actor(r), in.Link)
	if err != nil {
		h.fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"title": title, "added": added})
}

func (h *api) keep(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !panelapi.Decode(w, r, &in) {
		return
	}
	if err := h.lib.Keep(r.Context(), h.access.Actor(r), in.ID); err != nil {
		h.fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *api) remove(w http.ResponseWriter, r *http.Request) {
	if err := h.lib.Store.Remove(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"ok": true})
}

// kinds says what the ids of a text are, so the panel can draw them. Like the
// files it is not behind the switch: that one is for searching and saving.
func (h *api) kinds(w http.ResponseWriter, r *http.Request) {
	list, err := h.lib.Describe(r.Context(), validIDs(strings.Split(r.URL.Query().Get("ids"), ",")))
	if err != nil {
		h.fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": panelapi.List(list)})
}

func (h *api) file(w http.ResponseWriter, r *http.Request) {
	f, err := h.lib.File(r.Context(), r.PathValue("id"), r.URL.Query().Get("thumb") != "")
	if err != nil {
		h.fail(w, err)
		return
	}
	// The bytes of an id never change, so the browser may keep them.
	w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(int((24*time.Hour).Seconds())))
	w.Header().Set("Content-Type", f.Type)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(f.Data) // a browser that went away is not our fault
}
