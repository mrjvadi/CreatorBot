package admins_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/admins"
)

type flags struct{ Read, Manage, Base bool }

func (f flags) Has(p admins.Permission) bool {
	switch p {
	case "read":
		return f.Read
	case "manage":
		return f.Manage
	case "base":
		return f.Base
	}
	return false
}

var httpRules = admins.Rules[flags]{Catalog: []admins.Permission{"read", "manage", "base"}, Manage: "manage"}

// repo keeps admins in a map and judges changes with the real rule.
type repo map[int64]admins.Admin[flags]

func (m repo) Admin(_ context.Context, id int64) (admins.Admin[flags], error) {
	a, ok := m[id]
	if !ok {
		return a, admins.ErrNotFound
	}
	return a, nil
}

func (m repo) Admins(context.Context) ([]admins.Admin[flags], error) {
	var out []admins.Admin[flags]
	for _, a := range m {
		out = append(out, a)
	}
	return out, nil
}

func (m repo) ChangeAdmin(_ context.Context, actor, id int64, p *flags) (admins.Admin[flags], error) {
	a, ok := m[actor]
	if !ok {
		return admins.Admin[flags]{}, admins.ErrNotFound
	}
	target, exists := m[id]
	if !exists {
		target = admins.Admin[flags]{TelegramID: id}
	}
	if err := httpRules.Authorize(a, target, exists, p); err != nil {
		return admins.Admin[flags]{}, err
	}
	switch {
	case p == nil && !exists:
		return admins.Admin[flags]{}, admins.ErrNotFound
	case p == nil:
		delete(m, id)
		return admins.Admin[flags]{}, nil
	}
	target.Perms = *p
	m[id] = target
	return target, nil
}

const (
	ownerID   = int64(1)
	managerID = int64(2) // manage and read
	readerID  = int64(3) // read only
)

type rig struct {
	repo    repo
	mux     *http.ServeMux
	actor   int64
	changes []string
}

func newRig(upsert bool) *rig {
	r := &rig{mux: http.NewServeMux(), actor: ownerID, repo: repo{
		ownerID:   {TelegramID: ownerID, IsOwner: true},
		managerID: {TelegramID: managerID, Perms: flags{Read: true, Manage: true}},
		readerID:  {TelegramID: readerID, Perms: flags{Read: true}},
	}}
	e := admins.Handlers(admins.HTTP[flags]{Repo: r.repo, Rules: httpRules, Full: flags{true, true, true},
		Flags: func(p *flags) []admins.Flag {
			return []admins.Flag{{Key: "read", On: &p.Read}, {Key: "manage", On: &p.Manage}, {Key: "base", On: &p.Base}}
		},
		Actor: func(*http.Request) admins.Admin[flags] { return r.repo[r.actor] },
		StoreErr: func(w http.ResponseWriter, err error) {
			if errors.Is(err, admins.ErrNotFound) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		},
		Changed: func(_ *http.Request, action string, _ int64) { r.changes = append(r.changes, action) },
	})
	r.mux.Handle("GET /api/admins", e.List)
	r.mux.Handle("DELETE /api/admins/{id}", e.Remove)
	if upsert {
		r.mux.Handle("PUT /api/admins/{id}", e.Put)
	} else {
		r.mux.Handle("POST /api/admins", e.Add)
		r.mux.Handle("PATCH /api/admins/{id}", e.Patch)
	}
	return r
}

func (r *rig) do(t *testing.T, actor int64, method, path, body string, status int, reason string) map[string]any {
	t.Helper()
	r.actor = actor
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != status || (reason != "" && out["error"] != reason) {
		t.Fatalf("%d %s %s %s: got %d %s", actor, method, path, body, w.Code, w.Body.String())
	}
	return out
}

func TestEveryRouteNeedsTheManagePermission(t *testing.T) {
	for _, upsert := range []bool{false, true} {
		r := newRig(upsert)
		routes := [][2]string{{"GET", "/api/admins"}, {"DELETE", "/api/admins/2"}, {"POST", "/api/admins"}, {"PATCH", "/api/admins/2"}}
		if upsert {
			routes = [][2]string{{"GET", "/api/admins"}, {"DELETE", "/api/admins/2"}, {"PUT", "/api/admins/2"}}
		}
		// a readerID, and somebody who is no admin at all
		for _, actor := range []int64{readerID, 99} {
			for _, rt := range routes {
				r.do(t, actor, rt[0], rt[1], `{"perms":{}}`, http.StatusForbidden, "")
			}
		}
		if len(r.repo) != 3 || len(r.changes) != 0 {
			t.Fatal("something changed", r.repo, r.changes)
		}
	}
}

func TestNobodyLocksEverybodyOut(t *testing.T) {
	for _, upsert := range []bool{false, true} {
		r := newRig(upsert)
		change := "PATCH"
		if upsert {
			change = "PUT"
		}
		// the owner can be neither changed nor removed, by anybody
		for _, actor := range []int64{ownerID, managerID} {
			r.do(t, actor, change, "/api/admins/1", `{"perms":{"manage":false}}`, 400, "owner_fixed")
			r.do(t, actor, "DELETE", "/api/admins/1", "", 400, "owner_fixed")
		}
		// nobody removes themselves
		r.do(t, managerID, "DELETE", "/api/admins/2", "", 400, "not_yourself")
		// even after the last manager gives managing up, the owner still has it
		r.do(t, managerID, change, "/api/admins/2", `{"perms":{"manage":false}}`, 200, "")
		r.do(t, managerID, "GET", "/api/admins", "", 403, "")
		r.do(t, ownerID, "GET", "/api/admins", "", 200, "")
	}
}

func TestPostAddsAndPatchMerges(t *testing.T) {
	r := newRig(false)
	r.do(t, managerID, "POST", "/api/admins", `{"telegram_id":0,"perms":{}}`, 400, "invalid")
	r.do(t, managerID, "POST", "/api/admins", `{"telegram_id":3,"perms":{}}`, 409, "exists")
	r.do(t, managerID, "POST", "/api/admins", `{"telegram_id":4,"perms":{"base":true}}`, 403, "cannot_change")
	r.do(t, managerID, "POST", "/api/admins", `{"telegram_id":4,"perms":{"nonsense":true}}`, 400, "bad request body")
	r.do(t, managerID, "POST", "/api/admins", `{"telegram_id":4,"rank":1}`, 400, "")
	got := r.do(t, managerID, "POST", "/api/admins", `{"telegram_id":4,"perms":{"read":true}}`, 201, "")
	want := map[string]any{"read": true, "manage": false, "base": false}
	a, _ := got["admin"].(map[string]any)
	perms, _ := a["perms"].(map[string]any)
	if a["telegram_id"] != float64(4) || a["owner"] != false || len(perms) != len(want) || perms["read"] != true {
		t.Fatal(got)
	}
	r.do(t, managerID, "PATCH", "/api/admins/4", `{"perms":{"manage":true,"read":null}}`, 200, "")
	if r.repo[4].Perms != (flags{Read: true, Manage: true}) {
		t.Fatal(r.repo[4])
	}
	r.do(t, managerID, "PATCH", "/api/admins/4", `{"telegram_id":9,"perms":{}}`, 400, "")
	r.do(t, managerID, "PATCH", "/api/admins/44", `{"perms":{}}`, 404, "")
	r.do(t, managerID, "DELETE", "/api/admins/4", "", 200, "")
	r.do(t, managerID, "DELETE", "/api/admins/4", "", 404, "")
	if !slices.Equal(r.changes, []string{admins.Added, admins.Updated, admins.Removed}) {
		t.Fatal(r.changes)
	}
}

func TestPutSetsTheWholeSetAndAManagerCannotStripMore(t *testing.T) {
	r := newRig(true)
	r.do(t, ownerID, "PUT", "/api/admins/5", `{"perms":{"base":true}}`, 200, "")
	// a manager without "base" can neither give it nor take it away
	r.do(t, managerID, "PUT", "/api/admins/5", `{"perms":{}}`, 403, "cannot_change")
	r.do(t, managerID, "DELETE", "/api/admins/5", "", 403, "cannot_change")
	r.do(t, ownerID, "PUT", "/api/admins/5", `{"perms":{"read":true}}`, 200, "")
	if r.repo[5].Perms != (flags{Read: true}) {
		t.Fatal(r.repo[5])
	}
}
