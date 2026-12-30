package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// tgFake answers like tgagentd's admin subjects, as far as the hub cares:
// it records who the actor was and every secret it was handed.
type tgFake struct {
	*fakeConsole
	mu      sync.Mutex
	actors  []int64
	calls   []string
	secrets []string // everything secret that reached the "wire"
	policy  tgagentv1.Policy
	step    func(step string, in console.TGLoginStep) (tgagentv1.LoginReply, error)
	removed []string
}

func (f *tgFake) rec(actor int64, call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actors = append(f.actors, actor)
	f.calls = append(f.calls, call)
}

func (f *tgFake) TGAccounts(_ context.Context, a int64) (tgagentv1.AccountsReply, error) {
	f.rec(a, "accounts")
	return tgagentv1.AccountsReply{}, nil // nil slice: the hub must answer []
}
func (f *tgFake) TGAccount(_ context.Context, a int64, n string) (tgagentv1.AccountReply, error) {
	f.rec(a, "account:"+n)
	if n == "ghost" {
		return tgagentv1.AccountReply{}, errorsv1.New(errorsv1.CodeNotFound, "no such account").WithReason(tgagentv1.ReasonAccountNotFound)
	}
	return tgagentv1.AccountReply{Account: tgagentv1.AccountSummary{Name: n, LoggedIn: true, Callers: []string{}}, Proxy: "socks5://***@h:1"}, nil
}
func (f *tgFake) TGTest(_ context.Context, a int64, n string) (tgagentv1.TestReply, error) {
	f.rec(a, "test:"+n)
	return tgagentv1.TestReply{OK: true, UserID: 7, Username: "me", DurationMS: 120}, nil
}
func (f *tgFake) TGRemove(_ context.Context, a int64, n, c string, local bool) (tgagentv1.RemoveReply, error) {
	f.rec(a, "remove:"+n)
	if n == "busy" {
		return tgagentv1.RemoveReply{}, errorsv1.New(errorsv1.CodeConflict, "a call is in flight").WithReason(tgagentv1.ReasonInUse)
	}
	f.removed = append(f.removed, n)
	return tgagentv1.RemoveReply{Removed: true}, nil
}
func (f *tgFake) TGPolicyGet(_ context.Context, a int64, n string) (tgagentv1.PolicyGetReply, error) {
	f.rec(a, "policy.get:"+n)
	return tgagentv1.PolicyGetReply{Policy: f.policy, IsDefault: true}, nil
}
func (f *tgFake) TGPolicySet(_ context.Context, a int64, n string, p tgagentv1.Policy) (tgagentv1.PolicyGetReply, error) {
	f.rec(a, "policy.set:"+n)
	f.policy = p
	return tgagentv1.PolicyGetReply{Policy: p}, nil
}
func (f *tgFake) TGAudit(_ context.Context, a int64, n string, limit, offset int) (tgagentv1.AuditReply, error) {
	f.rec(a, "audit:"+n)
	return tgagentv1.AuditReply{}, nil
}
func (f *tgFake) TGLoginStart(_ context.Context, a int64, in console.TGLoginStart) (tgagentv1.LoginReply, error) {
	f.rec(a, "login.start:"+in.Name)
	f.mu.Lock()
	f.secrets = append(f.secrets, in.APIHash)
	f.mu.Unlock()
	return tgagentv1.LoginReply{FlowID: "flow1", Name: in.Name, Step: tgagentv1.StepQR, QRURL: "tg://login?token=abc"}, nil
}
func (f *tgFake) TGLoginStep(_ context.Context, a int64, step string, in console.TGLoginStep) (tgagentv1.LoginReply, error) {
	f.rec(a, "login."+step)
	f.mu.Lock()
	f.secrets = append(f.secrets, in.Phone, in.Code, in.Password)
	f.mu.Unlock()
	if f.step != nil {
		return f.step(step, in)
	}
	return tgagentv1.LoginReply{FlowID: in.FlowID, Name: "main", Step: tgagentv1.StepCode}, nil
}

func tgHarness(t *testing.T) (*harness, *tgFake) {
	h, fc, _ := consoleHarness(t)
	f := &tgFake{fakeConsole: fc}
	h.h.cfg.Console = f
	h.h.cfg.Admins = []int64{900, 901}
	h.h.cfg.TGAccountOwners = []int64{900}
	return h, f
}

const tgBase = "/api/admin/tg-accounts"

func TestTGAccountsAccess(t *testing.T) {
	h, f := tgHarness(t)
	customer, operator, owner := h.login(100), h.login(901), h.login(900)
	routes := []struct{ m, p, body string }{
		{"GET", tgBase, ""},
		{"GET", tgBase + "/main", ""},
		{"POST", tgBase + "/main/test", "{}"},
		{"POST", tgBase + "/main/remove", `{"confirm":"main"}`},
		{"GET", tgBase + "/main/policy", ""},
		{"POST", tgBase + "/main/policy", `{"write_allow":[],"callers":[]}`},
		{"GET", tgBase + "/main/audit", ""},
		{"POST", tgBase + "/login/start", `{"name":"main","api_id":1,"api_hash":"h","method":"qr"}`},
		{"POST", tgBase + "/login/phone", `{"flow_id":"f","phone":"+1"}`},
		{"POST", tgBase + "/login/code", `{"flow_id":"f","code":"1"}`},
		{"POST", tgBase + "/login/password", `{"flow_id":"f","password":"p"}`},
		{"POST", tgBase + "/login/qr", `{"flow_id":"f"}`},
		{"POST", tgBase + "/login/cancel", `{"flow_id":"f"}`},
	}
	for _, r := range routes {
		if w := h.do(r.m, r.p, nil, origin, r.body); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s: %d", r.m, r.p, w.Code)
		}
		if w := h.do(r.m, r.p, customer, origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("customer %s %s: %d", r.m, r.p, w.Code)
		}
		if w := h.do(r.m, r.p, operator, origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("operator who is not an owner %s %s: %d %s", r.m, r.p, w.Code, w.Body.String())
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("a refused session reached tgagent: %v", f.calls)
	}
	for _, r := range routes {
		if w := h.do(r.m, r.p, owner, origin, r.body); w.Code != http.StatusOK {
			t.Fatalf("owner %s %s: %d %s", r.m, r.p, w.Code, w.Body.String())
		}
	}
	// a write from another origin is refused even for the owner
	n := len(f.calls)
	for _, r := range routes {
		if r.m != "POST" {
			continue
		}
		if w := h.do(r.m, r.p, owner, map[string]string{"Origin": "https://evil.example", "Content-Type": "application/json"}, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin %s: %d", r.p, w.Code)
		}
	}
	if len(f.calls) != n {
		t.Fatal("a cross-origin write reached tgagent")
	}
}

func TestTGAccountsOwnerMustAlsoBeAdmin(t *testing.T) {
	h, _ := tgHarness(t)
	h.h.cfg.TGAccountOwners = []int64{900, 555} // 555 is no admin
	if w := h.do("GET", tgBase, h.login(555), nil, ""); w.Code != http.StatusForbidden {
		t.Fatalf("%d", w.Code)
	}
}

func TestTGAccountsOffWhenNoOwners(t *testing.T) {
	h, f := tgHarness(t)
	h.h.cfg.TGAccountOwners = nil
	for _, who := range []*http.Cookie{h.login(900), h.login(901), h.login(100)} {
		if w := h.do("GET", tgBase, who, nil, ""); w.Code != http.StatusForbidden && w.Code != http.StatusNotImplemented {
			t.Fatalf("%d", w.Code)
		}
	}
	// an admin gets 501 (the feature is off), and the nav flag is false for everyone
	expect(t, h.do("GET", tgBase, h.login(900), nil, ""), http.StatusNotImplemented)
	expect(t, h.do("POST", tgBase+"/login/start", h.login(900), origin, `{"name":"a","api_id":1,"api_hash":"h","method":"qr"}`), http.StatusNotImplemented)
	if w := h.do("GET", "/api/me", h.login(900), nil, ""); !strings.Contains(w.Body.String(), `"tg_accounts":false`) {
		t.Fatal(w.Body.String())
	}
	if len(f.calls) != 0 {
		t.Fatal(f.calls)
	}
	// a console that cannot reach tgagent is off as well
	h2, _, _ := consoleHarness(t)
	h2.h.cfg.TGAccountOwners = []int64{900}
	expect(t, h2.do("GET", tgBase, h2.login(900), nil, ""), http.StatusNotImplemented)
}

func TestMeSaysWhoMayOpenTGAccounts(t *testing.T) {
	h, _ := tgHarness(t)
	for id, want := range map[int64]string{900: `"tg_accounts":true`, 901: `"tg_accounts":false`, 100: `"tg_accounts":false`} {
		if w := h.do("GET", "/api/me", h.login(id), nil, ""); !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%d: %s", id, w.Body.String())
		}
	}
}

func TestTGActorIsTheSessionNotTheBody(t *testing.T) {
	h, f := tgHarness(t)
	owner := h.login(900)
	hostile := `{"actor":1,"caller":{"service_id":"x","service_key":"y"},"admin":{"actor":2},"flow_id":"f","phone":"+1","code":"1","password":"p","confirm":"main","name":"main","api_id":1,"api_hash":"h","method":"qr","write_allow":[],"callers":[]}`
	for _, p := range []string{"/login/start", "/login/phone", "/login/qr", "/login/cancel", "/main/remove", "/main/policy", "/main/test"} {
		expect(t, h.do("POST", tgBase+p, owner, origin, hostile), 200)
	}
	expect(t, h.do("GET", tgBase, owner, nil, ""), 200)
	if len(f.actors) != 8 {
		t.Fatalf("%v", f.calls)
	}
	for i, a := range f.actors {
		if a != 900 {
			t.Fatalf("%s ran as %d", f.calls[i], a)
		}
	}
}

func TestTGSecretsAreNeverLoggedOrEchoed(t *testing.T) {
	h, f := tgHarness(t)
	var logs bytes.Buffer
	h.h.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	owner := h.login(900)
	const apiHash, phone, code, pass = "APIHASH-9f3a1c", "+989121234567", "48151", "p@ss-w0rd-ZZ"
	// make the daemon fail in a way that reaches the hub's error log
	f.step = func(step string, in console.TGLoginStep) (tgagentv1.LoginReply, error) {
		return tgagentv1.LoginReply{}, errors.New("nats down")
	}
	var all strings.Builder
	post := func(p, body string) {
		w := h.do("POST", tgBase+p, owner, origin, body)
		all.WriteString(w.Body.String())
		for k, v := range w.Header() {
			all.WriteString(k + strings.Join(v, ","))
		}
	}
	post("/login/start", `{"name":"main","api_id":12345,"api_hash":"`+apiHash+`","method":"phone","proxy":"socks5://u:pw@h:1"}`)
	post("/login/phone", `{"flow_id":"flow1","phone":"`+phone+`"}`)
	post("/login/code", `{"flow_id":"flow1","code":"`+code+`"}`)
	post("/login/password", `{"flow_id":"flow1","password":"`+pass+`"}`)
	// invalid bodies too: the error text must not repeat what was sent
	post("/login/start", `{"name":"BAD NAME","api_id":1,"api_hash":"`+apiHash+`","method":"phone"}`)
	post("/login/password", `{"flow_id":"`+strings.Repeat("x", 300)+`","password":"`+pass+`"}`)
	post("/login/start", `{"name":"main","api_id":1,"api_hash":"`+apiHash+`","method":"phone"`) // truncated JSON

	got := f.secrets
	for _, want := range []string{apiHash, phone, code, pass} {
		found := false
		for _, s := range got {
			if s == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("the secret %q never reached the subject", want)
		}
	}
	if logs.Len() == 0 {
		t.Fatal("expected the forced failure to be logged, or the test checks nothing")
	}
	for _, s := range []string{apiHash, phone, code, pass, "u:pw"} {
		if strings.Contains(logs.String(), s) {
			t.Fatalf("secret %q is in the log:\n%s", s, logs.String())
		}
		if strings.Contains(all.String(), s) {
			t.Fatalf("secret %q is echoed in a response", s)
		}
	}
	// secrets in a URL or query are not read at all
	f.calls = nil
	expect(t, h.do("POST", tgBase+"/login/phone?phone=%2B1&flow_id=f", owner, origin, `{}`), 400)
	if len(f.calls) != 0 {
		t.Fatal("a query string reached the subject")
	}
}

func TestTGLoginRateLimitIsPerSession(t *testing.T) {
	h, _ := tgHarness(t)
	h.h.cfg.Admins = append(h.h.cfg.Admins, 902)
	h.h.cfg.TGAccountOwners = append(h.h.cfg.TGAccountOwners, 902)
	a, b := h.login(900), h.login(902)
	body := `{"flow_id":"f","code":"1"}`
	for i := 0; i < 10; i++ {
		expect(t, h.do("POST", tgBase+"/login/code", a, origin, body), 200)
	}
	w := h.do("POST", tgBase+"/login/code", a, origin, body)
	expect(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	// another session, another step of the same session: untouched
	expect(t, h.do("POST", tgBase+"/login/code", b, origin, body), 200)
	expect(t, h.do("POST", tgBase+"/login/qr", a, origin, `{"flow_id":"f"}`), 200)
	// the window passes
	h.now = h.now.Add(61 * time.Second)
	expect(t, h.do("POST", tgBase+"/login/code", h.login(900), origin, body), 200)
}

func TestTGLoginRecoverableErrorPassesThrough(t *testing.T) {
	h, f := tgHarness(t)
	owner := h.login(900)
	f.step = func(step string, in console.TGLoginStep) (tgagentv1.LoginReply, error) {
		return tgagentv1.LoginReply{FlowID: in.FlowID, Name: "main", Step: tgagentv1.StepPhone,
			Error: &tgagentv1.StepError{Reason: "code_expired", Message: "کد منقضی شد", RetryAfterSeconds: 30}}, nil
	}
	w := h.do("POST", tgBase+"/login/code", owner, origin, `{"flow_id":"f","code":"1"}`)
	expect(t, w, 200)
	var rep tgagentv1.LoginReply
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil || rep.Error == nil || rep.Error.Reason != "code_expired" || rep.Error.RetryAfterSeconds != 30 || rep.Step != tgagentv1.StepPhone {
		t.Fatalf("%v %s", err, w.Body.String())
	}
}

func TestTGValidation(t *testing.T) {
	h, f := tgHarness(t)
	o := h.login(900)
	for _, c := range []struct{ p, body string }{
		{"/login/start", `{"name":"Bad Name","api_id":1,"api_hash":"h","method":"qr"}`},
		{"/login/start", `{"name":"ok","api_id":0,"api_hash":"h","method":"qr"}`},
		{"/login/start", `{"name":"ok","api_id":1,"api_hash":"","method":"qr"}`},
		{"/login/start", `{"name":"ok","api_id":1,"api_hash":"h","method":"sms"}`},
		{"/login/phone", `{"flow_id":"","phone":"+1"}`},
		{"/login/phone", `{"flow_id":"f","phone":""}`},
		{"/login/code", `{"flow_id":"f"}`},
		{"/login/password", `{"flow_id":"f","password":""}`},
		{"/UPPER/remove", `{"confirm":"UPPER"}`},
		{"/main/remove", `{"confirm":"other"}`},
		{"/main/remove", `{"confirm":""}`},
		{"/main/policy", `{"write_allow":[],"callers":[],"max_new_recipients_per_day":-1}`},
		{"/main/policy", `{"write_allow":[],"callers":[],"flood_wait_cap_seconds":999999999}`},
		{"/main/policy", `{"write_allow":["` + strings.Repeat("a", 200) + `"],"callers":[]}`},
		{"/main/policy", `not json`},
	} {
		if w := h.do("POST", tgBase+c.p, o, origin, c.body); w.Code != http.StatusBadRequest {
			t.Fatalf("%s %s: %d", c.p, c.body, w.Code)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("invalid input reached tgagent: %v", f.calls)
	}
	expect(t, h.do("GET", tgBase+"/UPPER", o, nil, ""), 400)
}

func TestTGReadsAndRefusals(t *testing.T) {
	h, f := tgHarness(t)
	o := h.login(900)
	w := h.do("GET", tgBase, o, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"accounts":[]`) {
		t.Fatal(w.Body.String())
	}
	w = h.do("GET", tgBase+"/ghost", o, nil, "")
	expect(t, w, http.StatusNotFound)
	if !strings.Contains(w.Body.String(), `"reason":"account_not_found"`) {
		t.Fatal(w.Body.String())
	}
	w = h.do("POST", tgBase+"/busy/remove", o, origin, `{"confirm":"busy"}`)
	expect(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), `"reason":"in_use"`) {
		t.Fatal(w.Body.String())
	}
	w = h.do("GET", tgBase+"/main/audit?limit=9999&offset=-4", o, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"entries":[]`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", tgBase+"/main/remove", o, origin, `{"confirm":"main"}`), 200)
	if len(f.removed) != 1 || f.removed[0] != "main" {
		t.Fatal(f.removed)
	}
	// policy round trip: nil lists become []
	expect(t, h.do("POST", tgBase+"/main/policy", o, origin, `{"max_new_recipients_per_day":5}`), 200)
	w = h.do("GET", tgBase+"/main/policy", o, nil, "")
	if !strings.Contains(w.Body.String(), `"write_allow":[]`) || !strings.Contains(w.Body.String(), `"max_new_recipients_per_day":5`) {
		t.Fatal(w.Body.String())
	}
}

func TestCheckPolicy(t *testing.T) {
	if checkPolicy(tgagentv1.Policy{WriteAllow: []string{"@a", "bots"}, Callers: []string{"svc"}}) != "" {
		t.Fatal("a normal policy was refused")
	}
	if checkPolicy(tgagentv1.Policy{WriteAllow: []string{"a\nb"}}) == "" {
		t.Fatal("control characters passed")
	}
}
