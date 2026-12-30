package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// verFake answers like creator's rollout subjects: replays by key, and returns
// a configured refusal when asked to. It records every call.
type verFake struct {
	*fakeConsole
	mu    sync.Mutex
	calls []string
	keys  map[string]creatorv1.Rollout
	n     int
	err   error // returned by every command and query when set
}

func (v *verFake) rec(s string) { v.mu.Lock(); v.calls = append(v.calls, s); v.mu.Unlock() }

func (v *verFake) AdminVersions(_ context.Context, p string) (creatorv1.ProductVersionsList, error) {
	v.rec("versions|" + p)
	if v.err != nil {
		return creatorv1.ProductVersionsList{}, v.err
	}
	return creatorv1.ProductVersionsList{Items: []creatorv1.ProductVersions{{Product: "uploader", ProductTitle: "Uploader", Migrates: true,
		Versions: []creatorv1.VersionInfo{{ID: "v2", Version: "1.4.0", Released: true, Latest: true, Instances: 3, Running: 3}}}}}, nil
}

func (v *verFake) AdminVersionPrepare(_ context.Context, r creatorv1.PrepareVersion) (creatorv1.VersionPrep, error) {
	v.rec("prepare|" + r.Key + "|" + r.By + "|" + r.Product + "|" + r.Version)
	if v.err != nil {
		return creatorv1.VersionPrep{}, v.err
	}
	return creatorv1.VersionPrep{Product: r.Product, Version: r.Version, Servers: []creatorv1.VersionServer{{Server: "s1", Migration: "pending"}}}, nil
}

func (v *verFake) AdminRollouts(_ context.Context, q console.RolloutQuery) (creatorv1.RolloutList, error) {
	v.rec("rollouts|" + q.Product + "|" + string(q.State) + "|" + string(q.Kind))
	if v.err != nil {
		return creatorv1.RolloutList{}, v.err
	}
	return creatorv1.RolloutList{}, nil
}

func (v *verFake) AdminRollout(_ context.Context, q console.RolloutItemsQuery) (creatorv1.RolloutDetail, error) {
	v.rec("rollout|" + q.Rollout + "|" + string(q.ItemState))
	if v.err != nil {
		return creatorv1.RolloutDetail{}, v.err
	}
	return creatorv1.RolloutDetail{Rollout: creatorv1.Rollout{ID: q.Rollout, State: creatorv1.RolloutRunning}}, nil
}

func (v *verFake) cmd(name, key, by string) (creatorv1.Rollout, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.calls = append(v.calls, name+"|"+key+"|"+by)
	if v.err != nil {
		return creatorv1.Rollout{}, v.err
	}
	if key != "" {
		if r, ok := v.keys[key]; ok {
			return r, nil
		}
	}
	v.n++
	r := creatorv1.Rollout{ID: "ro" + string(rune('0'+v.n)), CreatedBy: by, State: creatorv1.RolloutRunning}
	if key != "" {
		v.keys[key] = r
	}
	return r, nil
}

func (v *verFake) AdminRolloutStart(_ context.Context, r creatorv1.StartRollout) (creatorv1.Rollout, error) {
	return v.cmd("start", r.Key, r.By+"|"+r.Product+"|"+r.FromVersion+">"+r.ToVersion+"|b"+string(rune('0'+r.BatchSize))+"|g"+boolS(r.IncludeGrace))
}
func (v *verFake) AdminRolloutPause(_ context.Context, r creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return v.cmd("pause", "", r.By+"|"+r.Rollout+"|"+r.Note)
}
func (v *verFake) AdminRolloutResume(_ context.Context, r creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return v.cmd("resume", "", r.By+"|"+r.Rollout)
}
func (v *verFake) AdminRolloutAbort(_ context.Context, r creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return v.cmd("abort", "", r.By+"|"+r.Rollout)
}
func (v *verFake) AdminInstanceUpgrade(_ context.Context, r creatorv1.UpgradeInstance) (creatorv1.Rollout, error) {
	return v.cmd("upgrade", r.Key, r.By+"|"+r.Instance+"|"+r.ToVersion)
}
func (v *verFake) AdminInstanceRollback(_ context.Context, r creatorv1.RollbackInstance) (creatorv1.Rollout, error) {
	return v.cmd("rollback", r.Key, r.By+"|"+r.Instance)
}

func boolS(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func verHarness(t *testing.T) (*harness, *verFake) {
	h, fc, _ := consoleHarness(t)
	vf := &verFake{fakeConsole: fc, keys: map[string]creatorv1.Rollout{}}
	h.h.cfg.Console = vf
	return h, vf
}

const intent = "intent-0001"

var verRoutes = []struct{ m, p, body string }{
	{"GET", "/api/admin/versions", ""},
	{"POST", "/api/admin/versions/prepare", `{"product":"uploader","version":"1.4.0"}`},
	{"GET", "/api/admin/rollouts", ""},
	{"GET", "/api/admin/rollouts/ro1", ""},
	{"POST", "/api/admin/rollouts", `{"product":"uploader","to_version":"1.4.0","intent":"` + intent + `"}`},
	{"POST", "/api/admin/rollouts/ro1/pause", "{}"},
	{"POST", "/api/admin/rollouts/ro1/resume", "{}"},
	{"POST", "/api/admin/rollouts/ro1/abort", "{}"},
	{"POST", "/api/admin/instances/inst-1/upgrade", `{"to_version":"1.4.0","intent":"` + intent + `"}`},
	{"POST", "/api/admin/instances/inst-1/rollback", `{"intent":"` + intent + `"}`},
}

func TestVersionRoutesAreOperatorOnly(t *testing.T) {
	h, vf := verHarness(t)
	customer, anon := h.login(100), (*http.Cookie)(nil)
	for _, r := range verRoutes {
		if w := h.do(r.m, r.p, customer, origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("customer %s %s: %d", r.m, r.p, w.Code)
		}
		if w := h.do(r.m, r.p, anon, origin, r.body); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s: %d", r.m, r.p, w.Code)
		}
	}
	if len(vf.calls) != 0 {
		t.Fatalf("a refused caller reached creator: %v", vf.calls)
	}
	// a write from another origin is refused even for the operator
	for _, r := range verRoutes {
		if r.m != "POST" {
			continue
		}
		if w := h.do(r.m, r.p, h.login(900), map[string]string{"Origin": "https://evil.example"}, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin %s: %d", r.p, w.Code)
		}
	}
	if len(vf.calls) != 0 {
		t.Fatalf("a cross-origin write reached creator: %v", vf.calls)
	}
	// the operator is let through everywhere
	for _, r := range verRoutes {
		if w := h.do(r.m, r.p, h.login(900), origin, r.body); w.Code != http.StatusOK {
			t.Fatalf("operator %s %s: %d %s", r.m, r.p, w.Code, w.Body.String())
		}
	}
	if len(vf.calls) != len(verRoutes) {
		t.Fatalf("calls: %v", vf.calls)
	}
}

func TestVersionRoutesOffWithoutVersionConsole(t *testing.T) {
	h, _, _ := consoleHarness(t)
	expect(t, h.do("GET", "/api/admin/versions", h.login(900), nil, ""), http.StatusNotImplemented)
	expect(t, h.do("POST", "/api/admin/rollouts/ro1/pause", h.login(900), origin, "{}"), http.StatusNotImplemented)
}

func TestHostileBodyCannotSetTheOperatorOrTheKey(t *testing.T) {
	h, vf := verHarness(t)
	a := h.login(900)
	hostile := `{"product":"uploader","to_version":"1.4.0","intent":"` + intent + `","by":"user:1","key":"mine","created_by":"user:1","caller":{"service_id":"x"}}`
	w := h.do("POST", "/api/admin/rollouts", a, origin, hostile)
	expect(t, w, 200)
	if got := vf.calls[0]; !strings.HasPrefix(got, "start|panel:ver:start:900:") || !strings.Contains(got, "|user:900|uploader|") {
		t.Fatal(got)
	}
	for _, p := range []string{"pause", "resume", "abort"} {
		expect(t, h.do("POST", "/api/admin/rollouts/ro1/"+p, a, origin, `{"by":"user:1","note":"why"}`), 200)
		if last := vf.calls[len(vf.calls)-1]; !strings.Contains(last, "|user:900|ro1") {
			t.Fatal(last)
		}
	}
	expect(t, h.do("POST", "/api/admin/instances/inst-1/upgrade", a, origin, `{"to_version":"1.4.0","intent":"`+intent+`","by":"user:1","key":"k"}`), 200)
	expect(t, h.do("POST", "/api/admin/instances/inst-1/rollback", a, origin, `{"intent":"`+intent+`","by":"user:1","key":"k"}`), 200)
	expect(t, h.do("POST", "/api/admin/versions/prepare", a, origin, `{"product":"uploader","version":"1.4.0","by":"user:1","key":"k"}`), 200)
	for _, c := range vf.calls {
		if strings.Contains(c, "user:1") && !strings.Contains(c, "user:900") || strings.Contains(c, "|mine|") || strings.Contains(c, "|k|") {
			t.Fatalf("hostile field reached creator: %s", c)
		}
	}
}

func TestStartKeyIsStablePerIntent(t *testing.T) {
	h, vf := verHarness(t)
	a := h.login(900)
	body := func(in string) string {
		return `{"product":"uploader","from_version":"1.3.0","to_version":"1.4.0","batch_size":2,"include_grace":true,"intent":"` + in + `"}`
	}
	id := func(w interface{ Bytes() []byte }) string {
		var r creatorv1.Rollout
		_ = json.Unmarshal(w.Bytes(), &r)
		return r.ID
	}
	w1 := h.do("POST", "/api/admin/rollouts", a, origin, body(intent))
	w2 := h.do("POST", "/api/admin/rollouts", a, origin, body(intent)) // double click
	expect(t, w1, 200)
	expect(t, w2, 200)
	if id(w1.Body) == "" || id(w1.Body) != id(w2.Body) {
		t.Fatalf("a repeat of one intent made a second rollout: %s / %s", w1.Body, w2.Body)
	}
	if !strings.Contains(vf.calls[0], "|user:900|uploader|1.3.0>1.4.0|b2|g1") {
		t.Fatal(vf.calls[0])
	}
	// a new dialog is a new intent
	w3 := h.do("POST", "/api/admin/rollouts", a, origin, body("intent-0002"))
	if id(w3.Body) == id(w1.Body) {
		t.Fatal("a new intent replayed the old rollout")
	}
	// another operator never shares a key
	h.h.cfg.Admins = append(h.h.cfg.Admins, 901)
	w4 := h.do("POST", "/api/admin/rollouts", h.login(901), origin, body(intent))
	if id(w4.Body) == id(w1.Body) {
		t.Fatal("two operators shared a key")
	}
	// batch defaults to 1
	h.do("POST", "/api/admin/rollouts", a, origin, `{"product":"uploader","to_version":"1.5.0","intent":"`+intent+`"}`)
	if last := vf.calls[len(vf.calls)-1]; !strings.Contains(last, "|b1|g0") {
		t.Fatal(last)
	}
}

func TestVersionFieldValidation(t *testing.T) {
	h, vf := verHarness(t)
	a := h.login(900)
	bad := []struct{ m, p, body string }{
		{"GET", "/api/admin/versions?product=Bad%20Slug", ""},
		{"GET", "/api/admin/rollouts?state=bogus", ""},
		{"GET", "/api/admin/rollouts?kind=bogus", ""},
		{"GET", "/api/admin/rollouts?instance=a%20b", ""},
		{"GET", "/api/admin/rollouts/ro1?item_state=bogus", ""},
		{"POST", "/api/admin/versions/prepare", `{"product":"uploader"}`},
		{"POST", "/api/admin/rollouts", `{"product":"uploader","to_version":"1.4.0"}`},                                                  // no intent
		{"POST", "/api/admin/rollouts", `{"product":"uploader","to_version":"1.4.0","batch_size":51,"intent":"` + intent + `"}`},        // too big
		{"POST", "/api/admin/rollouts", `{"product":"uploader","to_version":"1.4.0","batch_size":-1,"intent":"` + intent + `"}`},        // negative
		{"POST", "/api/admin/rollouts", `{"product":"uploader","from_version":"1.4.0","to_version":"1.4.0","intent":"` + intent + `"}`}, // same
		{"POST", "/api/admin/rollouts", `{"product":"uploader","to_version":"1.4 0","intent":"` + intent + `"}`},                        // bad version
		{"POST", "/api/admin/rollouts", `not json`},
		{"POST", "/api/admin/rollouts/ro1/pause", `{"note":"` + strings.Repeat("x", 201) + `"}`},
		{"POST", "/api/admin/instances/inst-1/upgrade", `{"to_version":"1.4.0"}`},
		{"POST", "/api/admin/instances/inst-1/rollback", `{}`},
	}
	for _, b := range bad {
		if w := h.do(b.m, b.p, a, origin, b.body); w.Code != http.StatusBadRequest {
			t.Fatalf("%s %s %s: %d %s", b.m, b.p, b.body, w.Code, w.Body.String())
		}
	}
	if len(vf.calls) != 0 {
		t.Fatalf("an invalid request reached creator: %v", vf.calls)
	}
	// the filters that are valid are passed through
	expect(t, h.do("GET", "/api/admin/rollouts?product=uploader&state=paused&kind=fleet", a, nil, ""), 200)
	if vf.calls[0] != "rollouts|uploader|paused|fleet" {
		t.Fatal(vf.calls[0])
	}
}

func TestEveryRouteMapsCreatorsRefusals(t *testing.T) {
	h, vf := verHarness(t)
	a := h.login(900)
	cases := []struct {
		reason string
		code   errorsv1.Code
		status int
	}{
		{creatorv1.ReasonRolloutActive, errorsv1.CodeFailedPrecondition, http.StatusConflict},
		{creatorv1.ReasonNothingToUpgrade, errorsv1.CodeFailedPrecondition, http.StatusConflict},
		{creatorv1.ReasonVersionNotReleased, errorsv1.CodeFailedPrecondition, http.StatusConflict},
		{creatorv1.ReasonWrongProduct, errorsv1.CodeInvalidArgument, http.StatusBadRequest},
		{creatorv1.ReasonRollbackFloor, errorsv1.CodeFailedPrecondition, http.StatusConflict},
		{creatorv1.ReasonRolloutFinished, errorsv1.CodeFailedPrecondition, http.StatusConflict},
		{creatorv1.ReasonRolloutNotPaused, errorsv1.CodeFailedPrecondition, http.StatusConflict},
		{"not_found_thing", errorsv1.CodeNotFound, http.StatusNotFound},
		{"x", errorsv1.CodeUnavailable, http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		vf.err = errorsv1.New(c.code, "creator says no").WithReason(c.reason)
		for _, r := range verRoutes {
			w := h.do(r.m, r.p, a, origin, r.body)
			if w.Code != c.status || !strings.Contains(w.Body.String(), `"reason":"`+c.reason+`"`) {
				t.Fatalf("%s %s with %s: %d %s", r.m, r.p, c.reason, w.Code, w.Body.String())
			}
		}
	}
	// an unmapped failure never leaks its text
	vf.err = context.DeadlineExceeded
	w := h.do("GET", "/api/admin/versions", a, nil, "")
	if w.Code == http.StatusOK || strings.Contains(w.Body.String(), "deadline") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	_ = time.Second
}

func TestCustomerInstanceHidesTheOperatorsUpgradeWords(t *testing.T) {
	i := creatorv1.Instance{ID: "i", Version: "1.3.0", PlanVersion: "1.4.0",
		Upgrade: &creatorv1.InstanceUpgrade{Rollout: "ro1", State: creatorv1.ItemRolledBack, Reason: "unhealthy", Phase: "verifying", Target: "1.4.0"}}
	b, _ := json.Marshal(toView(i))
	s := string(b)
	if strings.Contains(s, "unhealthy") || strings.Contains(s, "verifying") || strings.Contains(s, "ro1") || !strings.Contains(s, `"state":"rolled_back"`) {
		t.Fatal(s)
	}
	if i.Upgrade.Reason != "unhealthy" { // the original is untouched
		t.Fatal("toView mutated its input")
	}
}
