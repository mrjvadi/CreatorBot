package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// accessConsole is the fake console plus the access store.
type accessConsole struct {
	*fakeConsole
	mu    sync.Mutex
	perms map[string][]string
	log   []creatorv1.PanelAuditEntry
	set   []creatorv1.PanelAdminSetRequest
	down  bool
}

func (c *accessConsole) PanelAccess(_ context.Context, user string) (creatorv1.PanelAccess, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return creatorv1.PanelAccess{}, errors.New("creator is away")
	}
	return creatorv1.PanelAccess{Permissions: slices.Clone(c.perms[user])}, nil
}
func (c *accessConsole) PanelAdmins(context.Context) (creatorv1.PanelAdminList, error) {
	return creatorv1.PanelAdminList{}, nil
}
func (c *accessConsole) SetPanelAdmin(_ context.Context, r creatorv1.PanelAdminSetRequest) (creatorv1.PanelAccess, error) {
	c.set = append(c.set, r)
	return creatorv1.PanelAccess{Permissions: r.Permissions}, nil
}
func (c *accessConsole) PanelAudit(context.Context, creatorv1.PanelAuditRequest) (creatorv1.PanelAuditPage, error) {
	return creatorv1.PanelAuditPage{}, nil
}
func (c *accessConsole) AddPanelAudit(_ context.Context, e creatorv1.PanelAuditEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return errors.New("creator is away")
	}
	c.log = append(c.log, e)
	return nil
}
func (c *accessConsole) UserNotes(context.Context, string) (creatorv1.UserNoteList, error) {
	return creatorv1.UserNoteList{}, nil
}
func (c *accessConsole) AddUserNote(context.Context, string, string, string) (creatorv1.UserNoteList, error) {
	return creatorv1.UserNoteList{}, nil
}

const (
	testOwner    = int64(900)
	testRefunder = int64(901)
	testStaff    = int64(555)
	testStranger = int64(556)
)

func accessHub(t *testing.T) (*harness, *accessConsole) {
	t.Helper()
	r := newHarness(t)
	c := &accessConsole{fakeConsole: &fakeConsole{}, perms: map[string][]string{}}
	r.h.cfg.Console = c
	r.h.cfg.Admins = []int64{testOwner, testRefunder}
	r.h.cfg.RefundAdmins = []int64{testRefunder}
	return r, c
}

var wildcard = regexp.MustCompile(`\{[^}]+\}`)

// sample turns a route pattern into a request that matches it.
func sample(pattern string) (method, path string) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = http.MethodGet, pattern
	}
	return method, wildcard.ReplaceAllString(path, "1")
}

// do sends one same-origin request as who; the handler may panic on an empty
// fake, which still proves the gate let it through.
func do(r *harness, who int64, method, path string) (code int, body string) {
	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", r.h.origin)
	if who != 0 {
		rec := httptest.NewRecorder()
		r.h.sessions.Issue(rec, who, r.h.now())
		for _, c := range rec.Result().Cookies() {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	defer func() {
		if recover() != nil {
			code, body = http.StatusOK, "reached the handler"
		}
	}()
	r.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func refusedByPermission(code int, body string) bool {
	return code == http.StatusForbidden && (strings.Contains(body, "not a platform admin") || strings.Contains(body, "you do not have this permission"))
}

func TestEveryOperatorRouteDeclaresAndEnforcesAPermission(t *testing.T) {
	r, c := accessHub(t)
	var routes []string
	for _, p := range r.h.mux.patterns {
		if operatorRoute(p) {
			routes = append(routes, p)
		}
	}
	if len(routes) < 100 {
		t.Fatalf("only %d operator routes found", len(routes))
	}
	for p := range routePerms {
		if !slices.Contains(routes, p) {
			t.Errorf("declared but not registered: %q", p)
		}
	}
	for _, pattern := range routes {
		perm, ok := routePerms[pattern]
		if !ok {
			t.Errorf("no permission declared: %q", pattern)
			continue
		}
		method, path := sample(pattern)
		if code, _ := do(r, 0, method, path); code != http.StatusUnauthorized && code != http.StatusSeeOther {
			t.Errorf("%s logged out: %d", pattern, code)
		}
		if code, body := do(r, testStranger, method, path); !refusedByPermission(code, body) {
			t.Errorf("%s: a stranger got %d %s", pattern, code, body)
		}
		// A page admin holding every grantable permission but this one.
		others := slices.DeleteFunc(creatorv1.PanelPermissions(), func(p string) bool { return p == perm })
		c.perms["user:555"] = others
		if code, body := do(r, testStaff, method, path); !refusedByPermission(code, body) {
			t.Errorf("%s (%s): got through without it: %d %s", pattern, perm, code, body)
		}
		if creatorv1.ValidPanelPermissions([]string{perm}) {
			c.perms["user:555"] = []string{perm}
			if code, body := do(r, testStaff, method, path); refusedByPermission(code, body) {
				t.Errorf("%s: its own permission %q is not enough: %s", pattern, perm, body)
			}
		}
		delete(c.perms, "user:555")
		code, body := do(r, testOwner, method, path)
		if refusedByPermission(code, body) != (perm == permRefund) {
			t.Errorf("%s: owner got %d %s", pattern, code, body)
		}
		if code, body := do(r, testRefunder, method, path); refusedByPermission(code, body) {
			t.Errorf("%s: the refund owner got %d %s", pattern, code, body)
		}
	}
}

func TestMoneyDecisionsAndRefundsCannotBeGranted(t *testing.T) {
	r, c := accessHub(t)
	c.perms["user:555"] = []string{permFinanceDecide, permRefund, permOwner}
	if got := r.h.permissions(context.Background(), testStaff); len(got) != 0 {
		t.Fatalf("a table row gave %v", got)
	}
	r.h.cfg.RefundAdmins = nil
	for _, who := range []int64{testOwner, testRefunder, testStaff} {
		if code, _ := do(r, who, http.MethodPost, "/api/admin/finance/ledger/x/refund"); code != http.StatusForbidden {
			t.Errorf("%d may refund with nobody configured: %d", who, code)
		}
	}
	for _, body := range []string{`{"telegram_id":"556","permissions":["finance_decide"]}`, `{"telegram_id":"900","permissions":[]}`, `{"telegram_id":"901","remove":true}`} {
		rec := post(r, testOwner, "/api/admin/access/admins", body)
		if rec.Code < 400 {
			t.Errorf("%s: %d", body, rec.Code)
		}
	}
	if len(c.set) != 0 {
		t.Fatalf("reached creator: %+v", c.set)
	}
}

func post(r *harness, who int64, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", r.h.origin)
	cookies := httptest.NewRecorder()
	r.h.sessions.Issue(cookies, who, r.h.now())
	for _, c := range cookies.Result().Cookies() {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

func TestOperatorChangesAreLoggedWithoutSecrets(t *testing.T) {
	r, c := accessHub(t)
	c.perms["user:555"] = []string{creatorv1.PermServers}
	post(r, testStaff, "/api/admin/servers/s1/placement", `{"paused":true,"reason":"disk","token":"SECRET","password":"SECRET"}`)
	post(r, testStaff, "/api/admin/topups/1", `{"reason":"x"}`)
	if len(c.log) != 2 {
		t.Fatalf("log: %+v", c.log)
	}
	first := c.log[0]
	var after map[string]any
	if err := json.Unmarshal(first.After, &after); err != nil {
		t.Fatal(err)
	}
	if first.Actor != "user:555" || first.Action != "POST /api/admin/servers/{id}/placement" || first.Target != "/api/admin/servers/s1/placement" ||
		after["paused"] != true || after["reason"] != "disk" || strings.Contains(string(first.After), "SECRET") {
		t.Fatalf("%+v %s", first, first.After)
	}
	if !strings.Contains(string(c.log[1].After), "403") {
		t.Fatalf("a refused attempt: %s", c.log[1].After)
	}
}

func TestWhenCreatorIsAwayOnlyOwnersStayIn(t *testing.T) {
	r, c := accessHub(t)
	c.perms["user:555"] = []string{creatorv1.PermServers}
	c.down = true
	if code, _ := do(r, testStaff, http.MethodGet, "/api/admin/servers"); code != http.StatusForbidden {
		t.Errorf("staff: %d", code)
	}
	if code, body := do(r, testOwner, http.MethodGet, "/api/admin/servers"); refusedByPermission(code, body) {
		t.Errorf("owner: %d %s", code, body)
	}
}
