package broadcast

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

// The panel's routes over a Feed. The paths and the JSON are the ones the
// uploader has always served, which webkit's broadcast page reads.

// PanelStore is the least a Feed's routes need; *Feed is one.
type PanelStore interface {
	Broadcasts(ctx context.Context, limit int) ([]Post, error)
	CreateBroadcast(ctx context.Context, p Post) (Post, error)
	CancelBroadcast(ctx context.Context, id int64) error
}

// liveStore adds the routes of one broadcast, pauser adds pause and resume.
// A store without them does not get those routes.
type liveStore interface {
	Broadcast(ctx context.Context, id int64) (Post, error)
	ConfirmBroadcast(ctx context.Context, id int64) (Post, error)
	RequestBroadcastDelete(ctx context.Context, id int64) (int, error)
}

type pauser interface {
	Broadcast(ctx context.Context, id int64) (Post, error)
	PauseBroadcast(ctx context.Context, id int64) error
	ResumeBroadcast(ctx context.Context, id int64) error
}

// Panel serves a bot's broadcast routes. Store, Invalid, NotFound, Allow,
// Actor, Reply, Fail and Decode are required.
type Panel struct {
	Store             PanelStore
	Invalid, NotFound error
	// Allow says whether this admin may send and stop; when not it has already
	// answered. Reading the list needs no permission beyond the panel's own.
	Allow func(w http.ResponseWriter, r *http.Request) bool
	Actor func(r *http.Request) int64
	// Enabled is the owner's switch; nil means always on. Off refuses what
	// would send something new; stopping and deleting still work.
	Enabled func(ctx context.Context) bool
	// Item resolves the slug of a code broadcast to its id and title, or
	// answers and returns false. Nil means this bot has no codes.
	Item   func(w http.ResponseWriter, r *http.Request, slug string) (id, title string, ok bool)
	Reply  func(w http.ResponseWriter, status int, v any)
	Fail   func(w http.ResponseWriter, status int, msg string)
	Decode func(w http.ResponseWriter, r *http.Request, v any) bool
	Log    *slog.Logger
}

// Routes adds the broadcast routes to mux.
func (h Panel) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/broadcasts", h.list)
	mux.HandleFunc("POST /api/broadcasts", h.sending(h.create))
	mux.HandleFunc("POST /api/broadcasts/{id}/cancel", h.cancel)
	if live, ok := h.Store.(liveStore); ok {
		mux.HandleFunc("POST /api/broadcasts/draft", h.sending(h.draft))
		mux.HandleFunc("GET /api/broadcasts/{id}", h.read(live))
		mux.HandleFunc("POST /api/broadcasts/{id}/confirm", h.sending(h.confirm(live)))
		mux.HandleFunc("POST /api/broadcasts/{id}/delete-messages", h.deleteMessages(live))
	}
	if p, ok := h.Store.(pauser); ok {
		mux.HandleFunc("POST /api/broadcasts/{id}/pause", h.move(p, p.PauseBroadcast, "this broadcast is not running"))
		mux.HandleFunc("POST /api/broadcasts/{id}/resume", h.sending(h.move(p, p.ResumeBroadcast, "this broadcast is not paused")))
	}
}

// sending lets through who may send, while the switch is on.
func (h Panel) sending(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.Allow(w, r) {
			return
		}
		if h.Enabled != nil && !h.Enabled(r.Context()) {
			h.Fail(w, http.StatusForbidden, "broadcasts are switched off")
			return
		}
		next(w, r)
	}
}

func (h Panel) broken(w http.ResponseWriter, what, msg string, err error) {
	if h.Log != nil {
		h.Log.Error(what, "err", err)
	}
	h.Fail(w, http.StatusInternalServerError, msg)
}

// readErr answers a failure to read or change one broadcast.
func (h Panel) readErr(w http.ResponseWriter, what string, err error) {
	if errors.Is(err, h.NotFound) {
		h.Fail(w, http.StatusNotFound, "no such broadcast")
		return
	}
	h.broken(w, what, "could not do that", err)
}

// refused answers a post the store will not take, in its own words.
func (h Panel) refused(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, h.Invalid) {
		return false
	}
	h.Fail(w, http.StatusBadRequest, strings.TrimSuffix(err.Error(), ": "+h.Invalid.Error()))
	return true
}

func (h Panel) list(w http.ResponseWriter, r *http.Request) {
	posts, err := h.Store.Broadcasts(r.Context(), 50)
	if err != nil {
		h.broken(w, "list broadcasts", "could not load broadcasts", err)
		return
	}
	out := make([]View, 0, len(posts))
	for _, p := range posts {
		out = append(out, ViewOf(p))
	}
	h.Reply(w, http.StatusOK, out)
}

func (h Panel) id(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.Fail(w, http.StatusBadRequest, "bad broadcast id")
		return 0, false
	}
	return id, true
}

func (h Panel) cancel(w http.ResponseWriter, r *http.Request) {
	if !h.Allow(w, r) {
		return
	}
	id, ok := h.id(w, r)
	if !ok {
		return
	}
	if err := h.Store.CancelBroadcast(r.Context(), id); err != nil {
		if errors.Is(err, h.NotFound) {
			h.Fail(w, http.StatusConflict, "this broadcast is not running")
			return
		}
		h.broken(w, "cancel broadcast", "could not cancel", err)
		return
	}
	h.list(w, r)
}

func (h Panel) read(s liveStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id, ok := h.id(w, r); ok {
			h.one(w, r, s.Broadcast, id)
		}
	}
}

func (h Panel) one(w http.ResponseWriter, r *http.Request, read func(context.Context, int64) (Post, error), id int64) {
	p, err := read(r.Context(), id)
	if err != nil {
		h.readErr(w, "read broadcast", err)
		return
	}
	h.Reply(w, http.StatusOK, ViewOf(p))
}

func (h Panel) confirm(s liveStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.id(w, r)
		if !ok {
			return
		}
		p, err := s.ConfirmBroadcast(r.Context(), id)
		if errors.Is(err, h.NotFound) {
			h.Fail(w, http.StatusConflict, "this message is not ready to send")
			return
		}
		if err != nil {
			h.readErr(w, "confirm broadcast", err)
			return
		}
		h.Reply(w, http.StatusOK, ViewOf(p))
	}
}

func (h Panel) deleteMessages(s liveStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.Allow(w, r) {
			return
		}
		id, ok := h.id(w, r)
		if !ok {
			return
		}
		if _, err := s.RequestBroadcastDelete(r.Context(), id); err != nil {
			if errors.Is(err, h.NotFound) {
				h.Fail(w, http.StatusConflict, "nothing to delete: this message has not been sent")
				return
			}
			h.readErr(w, "delete broadcast messages", err)
			return
		}
		h.one(w, r, s.Broadcast, id)
	}
}

// move pauses or resumes. Pausing needs the permission here; resuming has
// already passed sending.
func (h Panel) move(s pauser, change func(context.Context, int64) error, refused string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.Allow(w, r) {
			return
		}
		id, ok := h.id(w, r)
		if !ok {
			return
		}
		if err := change(r.Context(), id); err != nil {
			if errors.Is(err, h.NotFound) {
				h.Fail(w, http.StatusConflict, refused)
				return
			}
			h.readErr(w, "move broadcast", err)
			return
		}
		h.one(w, r, s.Broadcast, id)
	}
}
