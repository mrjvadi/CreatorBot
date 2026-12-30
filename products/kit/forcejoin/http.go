package forcejoin

import (
	"context"
	"errors"
	"net/http"

	"github.com/mrjvadi/products/kit/joinlink"
	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/pgstore"
)

// HTTP serves the panel's lock routes:
//
//	GET    /api/locks              {items, off}
//	POST   /api/locks              {ref, title, url, source} -> 201 {lock, public}
//	PATCH  /api/locks/{id}         {title, url, source, renew, active, mode,
//	                               member_cap, join_request, reset_progress} -> {lock, public}
//	DELETE /api/locks/{id}
//	POST   /api/locks/{id}/check   {ok, result, has_link}
type HTTP struct {
	Service Service
	Allow   func(*http.Request) bool // may this request change locks
	Read    func(*http.Request) bool // may it list them; nil: every admin
	// Off reports that the lock feature is switched off. Optional.
	Off func(context.Context) bool
}

// View is a lock on the wire. The optional fields are absent for a product
// whose locks do not use them.
type View struct {
	ID          int64           `json:"id"`
	ChatID      int64           `json:"chat_id"`
	Title       string          `json:"title"`
	URL         string          `json:"url"`
	Active      bool            `json:"active"`
	Source      joinlink.Source `json:"source"`
	Kind        Kind            `json:"kind,omitempty"`
	Mode        Mode            `json:"mode,omitempty"`
	JoinRequest bool            `json:"join_request,omitempty"`
	MemberCap   int             `json:"member_cap,omitempty"`
}

// ViewOf renders l; kind and mode appear only when they differ from a plain
// mandatory chat lock.
func ViewOf(l Lock) View {
	v := View{ID: l.ID, ChatID: l.ChatID, Title: l.Title, URL: l.URL, Active: l.Active, Source: l.Source,
		JoinRequest: l.JoinRequest, MemberCap: l.MemberCap}
	if l.Kind != KindChat {
		v.Kind = l.Kind
	}
	if l.Mode != Mandatory {
		v.Mode = l.Mode
	}
	return v
}

type addBody struct {
	Ref       string          `json:"ref"`
	Title     string          `json:"title"`
	URL       string          `json:"url"`
	Source    joinlink.Source `json:"source"`
	Kind      Kind            `json:"kind"`
	Mode      Mode            `json:"mode"`
	MemberCap int             `json:"member_cap"`
}

type changeBody struct {
	Title         *string          `json:"title"`
	URL           *string          `json:"url"`
	Source        *joinlink.Source `json:"source"`
	Renew         bool             `json:"renew"`
	Active        *bool            `json:"active"`
	Mode          *Mode            `json:"mode"`
	MemberCap     *int             `json:"member_cap"`
	JoinRequest   *bool            `json:"join_request"`
	ResetProgress bool             `json:"reset_progress"`
}

// Routes registers the routes on mux.
func Routes(mux *http.ServeMux, h HTTP) {
	guard := func(pattern string, next http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if panelapi.Require(w, h.Allow != nil && h.Allow(r)) {
				next(w, r)
			}
		})
	}
	mux.HandleFunc("GET /api/locks", func(w http.ResponseWriter, r *http.Request) {
		if panelapi.Require(w, h.Read == nil || h.Read(r)) {
			h.list(w, r)
		}
	})
	guard("POST /api/locks", h.add)
	guard("PATCH /api/locks/{id}", h.change)
	guard("DELETE /api/locks/{id}", h.remove)
	guard("POST /api/locks/{id}/check", h.check)
}

func (h HTTP) list(w http.ResponseWriter, r *http.Request) {
	ls, err := h.Service.Repo.Locks(r.Context())
	if err != nil {
		failed(w, err)
		return
	}
	out := make([]View, 0, len(ls))
	for _, l := range ls {
		out = append(out, ViewOf(l))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": out, "off": h.Off != nil && h.Off(r.Context())})
}

func (h HTTP) add(w http.ResponseWriter, r *http.Request) {
	var b addBody
	if !panelapi.Decode(w, r, &b) {
		return
	}
	l, public, err := h.Service.Add(r.Context(), AddInput{Ref: b.Ref, Title: b.Title, URL: b.URL, Source: b.Source,
		Kind: b.Kind, Mode: b.Mode, MemberCap: b.MemberCap})
	if err != nil {
		failed(w, err)
		return
	}
	panelapi.Reply(w, http.StatusCreated, map[string]any{"lock": ViewOf(l), "public": public})
}

func (h HTTP) change(w http.ResponseWriter, r *http.Request) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return
	}
	var b changeBody
	if !panelapi.Decode(w, r, &b) {
		return
	}
	l, public, err := h.Service.Change(r.Context(), id, ChangeInput(b))
	if err != nil {
		failed(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"lock": ViewOf(l), "public": public})
}

func (h HTTP) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return
	}
	if err := h.Service.Repo.Delete(r.Context(), id); err != nil {
		failed(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h HTTP) check(w http.ResponseWriter, r *http.Request) {
	id, ok := panelapi.PathID(w, r)
	if !ok {
		return
	}
	l, err := h.Service.Lock(r.Context(), id)
	if err != nil {
		failed(w, err)
		return
	}
	res := h.Service.Verifier.Check(r.Context(), l.ChatID)
	panelapi.Reply(w, http.StatusOK, map[string]any{"result": res, "ok": res == CheckOK, "has_link": l.URL != ""})
}

// failed answers with the code of what went wrong.
func failed(w http.ResponseWriter, err error) {
	var refused Refusal
	switch {
	case errors.As(err, &refused):
		panelapi.Fail(w, http.StatusBadRequest, string(refused))
	case joinlink.Code(err) != "":
		panelapi.Fail(w, http.StatusBadRequest, joinlink.Code(err))
	case errors.Is(err, pgstore.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
	case errors.Is(err, pgstore.ErrConflict):
		panelapi.Fail(w, http.StatusConflict, "conflict")
	case errors.Is(err, pgstore.ErrInvalid):
		panelapi.Fail(w, http.StatusBadRequest, "invalid")
	default:
		panelapi.Fail(w, http.StatusInternalServerError, "internal")
	}
}
