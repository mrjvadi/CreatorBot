package link

import (
	"errors"
	"net/http"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/secretbox"
)

type pairView struct {
	Address     string     `json:"address"`
	Product     string     `json:"product"`
	Username    string     `json:"username"`
	Label       string     `json:"label"`
	Role        Role       `json:"role"`
	KeyID       uint16     `json:"key_id"`
	Connected   bool       `json:"connected"`
	Rotating    bool       `json:"rotating"`
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
}

func viewOf(p Pair) pairView {
	return pairView{Address: p.Address, Product: p.Product, Username: p.Username, Label: p.Label, Role: p.Role,
		KeyID: p.KeyID, Connected: p.ConnectedAt != nil && !p.Rotating, Rotating: p.Rotating,
		ConnectedAt: p.ConnectedAt, LastSeenAt: p.LastSeenAt, LastError: p.LastError}
}

// issuedView carries a key. It is sent exactly once, never logged, no-store.
type issuedView struct {
	Link  pairView `json:"link"`
	KeyID uint16   `json:"key_id"`
	Key   string   `json:"key"` // base64url, 32 bytes
}

// Routes mounts the pairing API of a product panel. The owner's browser
// drives it: the provider makes a key (POST /api/links), the browser writes it
// to the consumer (PUT /api/links/{address} on the consumer's panel) and then
// confirms it on the provider (POST /api/links/{address}/connected). can says
// whether the request's admin may manage links; every answer is no-store.
func Routes(mux *http.ServeMux, store Store, self Self, can func(*http.Request) bool) {
	h := &routes{store: store, self: self}
	handle := func(pattern string, f http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if panelapi.Require(w, can(r)) {
				f(w, r)
			}
		})
	}
	handle("GET /api/links/self", h.info)
	handle("GET /api/links", h.list)
	handle("POST /api/links", h.create)
	handle("PUT /api/links/{address}", h.put)
	handle("POST /api/links/{address}/connected", h.confirm)
	handle("POST /api/links/{address}/rotate", h.rotate)
	handle("DELETE /api/links/{address}", h.remove)
}

type routes struct {
	store Store
	self  Self
}

func (h *routes) info(w http.ResponseWriter, _ *http.Request) {
	panelapi.Reply(w, http.StatusOK, map[string]string{"address": h.self.Address, "product": h.self.Product, "username": h.self.username()})
}

func (h *routes) list(w http.ResponseWriter, r *http.Request) {
	ps, err := h.store.List(r.Context())
	if err != nil {
		storeFail(w, err)
		return
	}
	out := make([]pairView, 0, len(ps))
	for _, p := range ps {
		out = append(out, viewOf(p))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": out})
}

type pairBody struct {
	Address  string `json:"address"`
	Product  string `json:"product"`
	Username string `json:"username"`
	Label    string `json:"label"`
}

func (h *routes) create(w http.ResponseWriter, r *http.Request) {
	var b pairBody
	if !panelapi.Decode(w, r, &b) || !h.valid(w, b) {
		return
	}
	p, in, err := h.store.Create(r.Context(), NewPair(b))
	if err != nil {
		storeFail(w, err)
		return
	}
	sendKey(w, http.StatusCreated, p, in)
}

func (h *routes) put(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Product  string `json:"product"`
		Username string `json:"username"`
		Label    string `json:"label"`
		KeyID    uint16 `json:"key_id"`
		Key      string `json:"key"`
	}
	if !panelapi.Decode(w, r, &b) {
		return
	}
	key, err := linkv1.ParseKey(b.Key)
	pb := pairBody{Address: r.PathValue("address"), Product: b.Product, Username: b.Username, Label: b.Label}
	if err != nil {
		panelapi.Fail(w, http.StatusBadRequest, "invalid")
		return
	}
	if !h.valid(w, pb) {
		return
	}
	p, err := h.store.Put(r.Context(), NewPair(pb), Issued{KeyID: b.KeyID, Key: key})
	if err != nil {
		storeFail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"link": viewOf(p)})
}

// valid answers 400 unless b names another bot that could really be paired.
func (h *routes) valid(w http.ResponseWriter, b pairBody) bool {
	ok := linkv1.ValidAddress(b.Address) && b.Address != h.self.Address && b.Product != "" &&
		len(b.Product) <= 32 && len(b.Label) <= 64 && len(b.Username) <= linkv1.MaxUsername
	if !ok {
		panelapi.Fail(w, http.StatusBadRequest, "invalid")
	}
	return ok
}

func (h *routes) confirm(w http.ResponseWriter, r *http.Request) {
	p, err := h.store.Confirm(r.Context(), r.PathValue("address"))
	if err != nil {
		storeFail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"link": viewOf(p)})
}

func (h *routes) rotate(w http.ResponseWriter, r *http.Request) {
	p, in, err := h.store.Rotate(r.Context(), r.PathValue("address"))
	if err != nil {
		storeFail(w, err)
		return
	}
	sendKey(w, http.StatusOK, p, in)
}

func (h *routes) remove(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Delete(r.Context(), r.PathValue("address")); err != nil {
		storeFail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func sendKey(w http.ResponseWriter, code int, p Pair, in Issued) {
	panelapi.Reply(w, code, issuedView{Link: viewOf(p), KeyID: in.KeyID, Key: linkv1.EncodeKey(in.Key)})
}

// storeFail maps a store error to the short code the panel translates. The
// error text is never sent.
func storeFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pgstore.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
	case errors.Is(err, pgstore.ErrConflict):
		panelapi.Fail(w, http.StatusConflict, "conflict")
	case errors.Is(err, pgstore.ErrInvalid):
		panelapi.Fail(w, http.StatusBadRequest, "invalid")
	case errors.Is(err, secretbox.ErrNoKey):
		panelapi.Fail(w, http.StatusServiceUnavailable, "no_key")
	default:
		panelapi.Fail(w, http.StatusInternalServerError, "internal")
	}
}
