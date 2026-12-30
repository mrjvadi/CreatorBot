package hub

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Panel admins, the audit log and the internal notes on a user. The gate has
// already checked the permission of each route.

const noteMaxRunes = 2000

func (h *Hub) mountAccess() {
	route := func(pattern string, fn func(http.ResponseWriter, *http.Request, int64, console.AccessAdmin)) {
		h.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			id := h.user(r)
			switch {
			case id == 0:
				fail(w, http.StatusUnauthorized, "login required")
			case !h.isOperator(r, id):
				fail(w, http.StatusForbidden, "not a platform admin")
			case r.Method != http.MethodGet && !h.sameOrigin(r):
				fail(w, http.StatusForbidden, "forbidden")
			default:
				store, ok := h.accessAdmin()
				if !ok {
					fail(w, http.StatusNotImplemented, "access control is unavailable")
					return
				}
				fn(w, r, id, store)
			}
		})
	}
	route("GET /api/admin/access/admins", h.accessList)
	route("POST /api/admin/access/admins", h.accessSet)
	route("GET /api/admin/access/audit", h.auditList)
	route("GET /api/admin/users/{id}/notes", h.userNotes)
	route("POST /api/admin/users/{id}/notes", h.userNoteAdd)
}

type accessView struct {
	Owners []string               `json:"owners"`
	Admins []creatorv1.PanelAdmin `json:"admins"`
	// Grantable are the permissions the viewer may give or take.
	Grantable []string `json:"grantable"`
	All       []string `json:"all"`
}

func (h *Hub) accessList(w http.ResponseWriter, r *http.Request, id int64, store console.AccessAdmin) {
	h.answer(w, func() (any, error) {
		list, err := store.PanelAdmins(r.Context())
		if err != nil {
			return nil, err
		}
		held := h.permissions(r.Context(), id)
		v := accessView{Owners: []string{}, Admins: list.Items, All: creatorv1.PanelPermissions(), Grantable: []string{}}
		if v.Admins == nil {
			v.Admins = []creatorv1.PanelAdmin{}
		}
		for _, o := range h.cfg.Admins {
			v.Owners = append(v.Owners, console.User(o))
		}
		for _, p := range v.All {
			if slices.Contains(held, p) {
				v.Grantable = append(v.Grantable, p)
			}
		}
		return v, nil
	})
}

func (h *Hub) accessSet(w http.ResponseWriter, r *http.Request, id int64, store console.AccessAdmin) {
	var body struct {
		TelegramID  string   `json:"telegram_id"`
		Permissions []string `json:"permissions"`
		Remove      bool     `json:"remove"`
	}
	if !decode(w, r, &body) {
		return
	}
	target, err := strconv.ParseInt(strings.TrimSpace(body.TelegramID), 10, 64)
	switch {
	case err != nil || target <= 0 || target >= 1<<52:
		fail(w, http.StatusBadRequest, "invalid Telegram user")
	case h.isAdmin(target):
		fail(w, http.StatusForbidden, "an owner cannot be changed here")
	case !creatorv1.ValidPanelPermissions(body.Permissions):
		fail(w, http.StatusBadRequest, "unknown permission")
	default:
		h.answer(w, func() (any, error) {
			return store.SetPanelAdmin(r.Context(), creatorv1.PanelAdminSetRequest{
				User: console.User(target), Permissions: body.Permissions, Remove: body.Remove,
				Actor: console.User(id), ActorOwner: h.isAdmin(id),
			})
		})
	}
}

// auditList answers ?actor=<telegram id>&action=&period=&from=&to=&before=.
func (h *Hub) auditList(w http.ResponseWriter, r *http.Request, _ int64, store console.AccessAdmin) {
	q := r.URL.Query()
	req := creatorv1.PanelAuditRequest{Action: q.Get("action")}
	if v := strings.TrimSpace(q.Get("actor")); v != "" {
		actor, err := strconv.ParseInt(v, 10, 64)
		if err != nil || actor <= 0 {
			fail(w, http.StatusBadRequest, "invalid Telegram user")
			return
		}
		req.Actor = console.User(actor)
	}
	if v := q.Get("before"); v != "" {
		before, err := strconv.ParseInt(v, 10, 64)
		if err != nil || before <= 0 {
			fail(w, http.StatusBadRequest, "invalid cursor")
			return
		}
		req.Before = before
	}
	_, from, to, err := financeRange(r, h.now())
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.From, req.To = from, to
	h.answer(w, func() (any, error) { return store.PanelAudit(r.Context(), req) })
}

func (h *Hub) userNotes(w http.ResponseWriter, r *http.Request, _ int64, store console.AccessAdmin) {
	if user := adminTargetUser(w, r); user != "" {
		h.answer(w, func() (any, error) { return store.UserNotes(r.Context(), user) })
	}
}

func (h *Hub) userNoteAdd(w http.ResponseWriter, r *http.Request, id int64, store console.AccessAdmin) {
	user := adminTargetUser(w, r)
	if user == "" {
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	note := strings.TrimSpace(body.Note)
	if note == "" || len([]rune(note)) > noteMaxRunes {
		fail(w, http.StatusBadRequest, "a note of up to 2000 characters is required")
		return
	}
	// Creator writes the note and its audit line together.
	h.answer(w, func() (any, error) { return store.AddUserNote(r.Context(), user, console.User(id), note) })
}
