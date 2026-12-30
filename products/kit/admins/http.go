package admins

import (
	"context"
	"errors"
	"net/http"

	"github.com/mrjvadi/products/kit/panelapi"
)

// Repo is what the panel routes need; a product's store implements it on top
// of kit/adminstore.
type Repo[P Perms] interface {
	Admin(ctx context.Context, id int64) (Admin[P], error)
	Admins(ctx context.Context) ([]Admin[P], error)
	ChangeAdmin(ctx context.Context, actorID, targetID int64, perms *P) (Admin[P], error)
}

// Flag is one permission as the panel's JSON names it, and where it is kept.
type Flag struct {
	Key string
	On  *bool
}

// View is one admin as the panel reads them.
type View struct {
	TelegramID int64           `json:"telegram_id"`
	Owner      bool            `json:"owner"`
	Perms      map[string]bool `json:"perms"`
}

// The reasons a request is refused for, given to HTTP.Fail.
const (
	ReasonInvalid    = "invalid"          // 400: the id is not a person
	ReasonExists     = "exists"           // 409: POST of someone already an admin
	ReasonBadBody    = "bad request body" // 400: an unknown permission
	ReasonNotAllowed = "cannot_change"    // 403: ErrNotAllowed
	ReasonOwnerFixed = "owner_fixed"      // 400: ErrOwnerFixed
	ReasonSelf       = "not_yourself"     // 400: ErrSelf
)

// Changes reported to HTTP.Changed.
const (
	Added   = "admin.add"
	Updated = "admin.change"
	Removed = "admin.remove"
)

// HTTP is one product's admin routes. Every route needs Rules.Manage, and every
// change is judged by Rules.Authorize inside Repo.ChangeAdmin.
type HTTP[P Perms] struct {
	Repo  Repo[P]
	Rules Rules[P]
	// Full is every permission, shown for the owner.
	Full P
	// Flags lists p's permissions under their JSON names, pointing into p.
	Flags func(p *P) []Flag
	// Actor is the admin the request is from (panelapi.From).
	Actor func(r *http.Request) Admin[P]
	// Adjust, when set, fixes a whole set sent by the panel before it is used
	// (a permission every admin holds).
	Adjust func(p *P)
	// Fail answers a refusal; nil: {"error": reason}.
	Fail func(w http.ResponseWriter, status int, reason string)
	// Forbidden answers an actor without Rules.Manage; nil: panelapi.Require.
	Forbidden func(w http.ResponseWriter)
	// StoreErr answers every other store failure. Required.
	StoreErr func(w http.ResponseWriter, err error)
	// Changed, when set, is told about a change that happened (audit).
	Changed func(r *http.Request, action string, target int64)
	// Decode reads a request body; nil: panelapi.Decode.
	Decode func(w http.ResponseWriter, r *http.Request, v any) bool
	// The answers of a panel with other shapes; nil: {"items": …},
	// {"admin": …} and {"ok": true}.
	ReplyList    func(w http.ResponseWriter, items []View)
	ReplySaved   func(w http.ResponseWriter, r *http.Request, status int, a View)
	ReplyRemoved func(w http.ResponseWriter)
}

// Endpoints are the handlers a product registers. It writes the routes itself
// (the feature coverage check reads them from its sources): List, Remove and
// either Add and Patch, or Put.
type Endpoints struct {
	List   http.HandlerFunc // GET the admins
	Remove http.HandlerFunc // DELETE one, {id}
	Add    http.HandlerFunc // POST a new one
	Patch  http.HandlerFunc // PATCH {id}: the permissions it names
	Put    http.HandlerFunc // PUT {id}: the whole set, adding or changing
}

// Handlers builds the endpoints. A missing part is a programming error.
func Handlers[P Perms](h HTTP[P]) Endpoints {
	if h.Repo == nil || h.Flags == nil || h.Actor == nil || h.StoreErr == nil || h.Rules.Manage == "" {
		panic("admins: repo, rules, flags, actor and store errors are required")
	}
	h.defaults()
	return Endpoints{List: h.guard(h.list), Remove: h.guard(h.remove), Add: h.guard(h.add),
		Patch: h.guard(h.patch), Put: h.guard(h.put)}
}

func (h *HTTP[P]) defaults() {
	if h.Fail == nil {
		h.Fail = panelapi.Fail
	}
	if h.Forbidden == nil {
		h.Forbidden = func(w http.ResponseWriter) { panelapi.Require(w, false) }
	}
	if h.Decode == nil {
		h.Decode = panelapi.Decode
	}
	if h.ReplyList == nil {
		h.ReplyList = func(w http.ResponseWriter, items []View) {
			panelapi.Reply(w, http.StatusOK, map[string]any{"items": items})
		}
	}
	if h.ReplySaved == nil {
		h.ReplySaved = func(w http.ResponseWriter, _ *http.Request, status int, a View) {
			panelapi.Reply(w, status, map[string]any{"admin": a})
		}
	}
	if h.ReplyRemoved == nil {
		h.ReplyRemoved = func(w http.ResponseWriter) { panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true}) }
	}
}

// View is a as the panel reads them; the owner holds everything.
func (h HTTP[P]) View(a Admin[P]) View {
	p := a.Effective(h.Full)
	perms := map[string]bool{}
	for _, f := range h.Flags(&p) {
		perms[f.Key] = *f.On
	}
	return View{TelegramID: a.TelegramID, Owner: a.IsOwner, Perms: perms}
}

func (h HTTP[P]) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.Actor(r).Can(h.Rules.Manage) {
			h.Forbidden(w)
			return
		}
		next(w, r)
	}
}

func (h HTTP[P]) list(w http.ResponseWriter, r *http.Request) {
	all, err := h.Repo.Admins(r.Context())
	if err != nil {
		h.StoreErr(w, err)
		return
	}
	out := make([]View, 0, len(all))
	for _, a := range all {
		out = append(out, h.View(a))
	}
	h.ReplyList(w, out)
}

// body is what POST, PUT and PATCH read. A null flag is left alone.
type body struct {
	TelegramID int64            `json:"telegram_id"`
	Perms      map[string]*bool `json:"perms"`
}

// merge writes the named permissions into p; false for a name p has not got.
func (h HTTP[P]) merge(p *P, named map[string]*bool) bool {
	flags := h.Flags(p)
	known := make(map[string]*bool, len(flags))
	for _, f := range flags {
		known[f.Key] = f.On
	}
	for key, value := range named {
		dst, ok := known[key]
		if !ok {
			return false
		}
		if value != nil {
			*dst = *value
		}
	}
	return true
}

// read decodes a request; onlyPerms refuses a telegram_id in the body, where
// the path already names the admin.
func (h HTTP[P]) read(w http.ResponseWriter, r *http.Request, onlyPerms bool) (body, bool) {
	var b body
	if onlyPerms {
		var in struct {
			Perms map[string]*bool `json:"perms"`
		}
		ok := h.Decode(w, r, &in)
		b.Perms = in.Perms
		return b, ok
	}
	return b, h.Decode(w, r, &b)
}

// whole is the permission set a request describes from nothing.
func (h HTTP[P]) whole(w http.ResponseWriter, named map[string]*bool) (P, bool) {
	var p P
	if !h.merge(&p, named) {
		h.Fail(w, http.StatusBadRequest, ReasonBadBody)
		return p, false
	}
	if h.Adjust != nil {
		h.Adjust(&p)
	}
	return p, true
}

func (h HTTP[P]) add(w http.ResponseWriter, r *http.Request) {
	b, ok := h.read(w, r, false)
	if !ok {
		return
	}
	if b.TelegramID <= 0 {
		h.Fail(w, http.StatusBadRequest, ReasonInvalid)
		return
	}
	p, ok := h.whole(w, b.Perms)
	if !ok {
		return
	}
	if _, err := h.Repo.Admin(r.Context(), b.TelegramID); err == nil {
		h.Fail(w, http.StatusConflict, ReasonExists)
		return
	} else if !errors.Is(err, ErrNotFound) {
		h.StoreErr(w, err)
		return
	}
	h.save(w, r, b.TelegramID, p, Added, http.StatusCreated)
}

func (h HTTP[P]) put(w http.ResponseWriter, r *http.Request) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return
	}
	b, ok := h.read(w, r, true)
	if !ok {
		return
	}
	p, ok := h.whole(w, b.Perms)
	if !ok {
		return
	}
	h.save(w, r, id, p, Updated, http.StatusOK)
}

func (h HTTP[P]) patch(w http.ResponseWriter, r *http.Request) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return
	}
	b, ok := h.read(w, r, true)
	if !ok {
		return
	}
	cur, err := h.Repo.Admin(r.Context(), id)
	if err != nil {
		h.StoreErr(w, err)
		return
	}
	// The rule is judged again inside the store, on the locked rows, so this
	// read only chooses what to merge into.
	p := cur.Perms
	if !h.merge(&p, b.Perms) {
		h.Fail(w, http.StatusBadRequest, ReasonBadBody)
		return
	}
	h.save(w, r, id, p, Updated, http.StatusOK)
}

func (h HTTP[P]) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return
	}
	if _, ok := h.apply(w, r, id, nil, Removed); ok {
		h.ReplyRemoved(w)
	}
}

// save stores a permission set and answers with the stored admin.
func (h HTTP[P]) save(w http.ResponseWriter, r *http.Request, id int64, p P, action string, status int) {
	if a, ok := h.apply(w, r, id, &p, action); ok {
		h.ReplySaved(w, r, status, h.View(a))
	}
}

// apply runs one change under the rule and answers its refusals.
func (h HTTP[P]) apply(w http.ResponseWriter, r *http.Request, id int64, p *P, action string) (Admin[P], bool) {
	a, err := h.Repo.ChangeAdmin(r.Context(), h.Actor(r).TelegramID, id, p)
	switch {
	case err == nil:
		if h.Changed != nil {
			h.Changed(r, action, id)
		}
		return a, true
	case errors.Is(err, ErrNotAllowed):
		h.Fail(w, http.StatusForbidden, ReasonNotAllowed)
	case errors.Is(err, ErrOwnerFixed):
		h.Fail(w, http.StatusBadRequest, ReasonOwnerFixed)
	case errors.Is(err, ErrSelf):
		h.Fail(w, http.StatusBadRequest, ReasonSelf)
	default:
		h.StoreErr(w, err)
	}
	return Admin[P]{}, false
}
