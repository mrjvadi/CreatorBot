package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/auth"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
)

type fakeSupportAgent struct {
	mu       sync.Mutex
	observed instance.Observed
	restarts []string
	err      error
}

func (f *fakeSupportAgent) Status(context.Context, string, string) (purchase.Status, error) {
	return purchase.Status{Observed: f.observed}, f.err
}

func (f *fakeSupportAgent) Restart(_ context.Context, key, server, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restarts = append(f.restarts, server+" "+id+" "+key)
	return f.err
}

type supportRig struct {
	*swapRig
	agent   *fakeSupportAgent
	support *api.Support
	monitor creatorv1.Caller

	mu      sync.Mutex
	methods []string
	answers map[string]string // method → body; "" → 401
}

func newSupportRig(t *testing.T) *supportRig {
	t.Helper()
	r := &supportRig{swapRig: newSwapRig(t), agent: &fakeSupportAgent{observed: instance.ObservedRunning},
		monitor: creatorv1.Caller{ServiceID: "monitor", ServiceKey: auth.ComputeServiceKey("secret", "monitor")},
		answers: map[string]string{
			"getMe":          `{"ok":true,"result":{"id":111111111,"is_bot":true,"username":"myfilesbot"}}`,
			"getWebhookInfo": `{"ok":true,"result":{"url":""}}`,
		}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		r.mu.Lock()
		defer r.mu.Unlock()
		r.methods = append(r.methods, method)
		body := r.answers[method]
		if body == "" {
			w.WriteHeader(http.StatusUnauthorized)
			body = `{"ok":false,"error_code":401,"description":"Unauthorized"}`
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	r.support = api.NewSupport(r.api, r.store, r.agent, srv.URL)
	return r
}

func (r *supportRig) check(t *testing.T, user string) (map[string]string, string) {
	t.Helper()
	r.now = r.now.Add(time.Minute)
	if _, err := r.store.Pool().Exec(context.Background(), `update instances set observed_at = $1`, r.now); err != nil {
		t.Fatal(err)
	}
	rep, err := r.support.Check(context.Background(), creatorv1.CheckRequest{Caller: r.monitor, Instance: r.inst, User: user})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range rep.Steps {
		got[s.Step] = strings.TrimSpace(s.Result + " " + s.Code)
	}
	wire, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	return got, string(wire)
}

func faultOf(err error) (string, string) {
	var f api.Fault
	errors.As(err, &f)
	return f.Code, f.Reason
}

func TestCheckReportsEachStepAndNeverTheToken(t *testing.T) {
	r := newSupportRig(t)
	got, wire := r.check(t, "user:7")
	want := map[string]string{"container": "ok", "health": "ok", "telegram": "ok", "updates": "unknown polling",
		"database": "unknown no_source", "activity": "unknown no_source"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	r.answers["getMe"] = ""
	got, revoked := r.check(t, "")
	if got["telegram"] != "bad bad_token" || got["updates"] != "unknown bad_token" {
		t.Errorf("revoked token: %v", got)
	}
	if strings.Contains(wire+revoked, "OLDtoken") {
		t.Fatal("the reply carries the token")
	}
	for _, m := range r.methods {
		if m != "getMe" && m != "getWebhookInfo" {
			t.Errorf("a check called %s", m)
		}
	}
}

func TestCheckJudgesAWebhookAndAStoppedBot(t *testing.T) {
	r := newSupportRig(t)
	r.answers["getWebhookInfo"] = `{"ok":true,"result":{"url":"https://hook.example/s3cret","pending_update_count":500}}`
	got, wire := r.check(t, "")
	if got["updates"] != "bad backlog" || strings.Contains(wire, "s3cret") {
		t.Errorf("backlog: %v %s", got, wire)
	}
	if _, err := r.store.Pool().Exec(context.Background(), `update instances set desired = 'stopped'`); err != nil {
		t.Fatal(err)
	}
	got, _ = r.check(t, "")
	if got["container"] != "bad stopped" || got["health"] != "unknown stopped" {
		t.Errorf("stopped bot: %v", got)
	}
}

func TestCheckIsOnceAMinuteAndOnlyForTheOwner(t *testing.T) {
	r := newSupportRig(t)
	ask := func(user string) (string, string) {
		_, err := r.support.Check(context.Background(), creatorv1.CheckRequest{Caller: r.monitor, Instance: r.inst, User: user})
		return faultOf(err)
	}
	if code, _ := ask("user:8"); code != api.CodeNotFound {
		t.Errorf("someone else's bot: %q", code)
	}
	if code, _ := ask("user:7"); code != "" {
		t.Errorf("first check: %q", code)
	}
	if _, reason := ask("user:7"); reason != creatorv1.ReasonTooSoon {
		t.Errorf("second check in the same minute: %q", reason)
	}
}

func TestRestartGoesToTheBotsServerOnceAMinute(t *testing.T) {
	r := newSupportRig(t)
	before := r.storedSettings(t)
	ask := func(who creatorv1.Caller) (string, string) {
		_, err := r.support.Restart(context.Background(), creatorv1.RestartRequest{Caller: who, Instance: r.inst, Operator: "tg:5"})
		return faultOf(err)
	}
	if code, _ := ask(r.edge); code != api.CodePermissionDenied {
		t.Errorf("a service that is not support: %q", code)
	}
	if code, _ := ask(r.monitor); code != "" {
		t.Fatalf("restart: %q", code)
	}
	if _, reason := ask(r.hub); reason != creatorv1.ReasonTooSoon {
		t.Errorf("twice in a minute: %q", reason)
	}
	if len(r.agent.restarts) != 1 || !strings.HasPrefix(r.agent.restarts[0], "srv_1 "+r.inst+" ") {
		t.Fatalf("restarts = %v", r.agent.restarts)
	}
	if after := r.storedSettings(t); after["bot_token"] != before["bot_token"] {
		t.Fatal("restart changed the token")
	}
	r.now = r.now.Add(time.Minute)
	r.agent.err = errorsv1.New(errorsv1.CodeFailedPrecondition, "upgrading")
	if code, _ := ask(r.hub); code != api.CodeFailedPrecondition {
		t.Errorf("the agent's refusal: %q", code)
	}
	r.now = r.now.Add(time.Minute)
	r.agent.err = errors.New("no responders")
	if code, _ := ask(r.hub); code != api.CodeUnavailable {
		t.Errorf("a silent or old agent: %q", code)
	}
}

func TestFindABotByItsName(t *testing.T) {
	r := newSupportRig(t)
	got, err := r.support.Find(context.Background(), creatorv1.FindRequest{Caller: r.monitor, Username: "@myfilesBOT"})
	if err != nil || got.ID != r.inst {
		t.Fatalf("find: %+v %v", got, err)
	}
	_, err = r.support.Find(context.Background(), creatorv1.FindRequest{Caller: r.monitor, Username: "nobody_bot"})
	if code, _ := faultOf(err); code != api.CodeNotFound {
		t.Errorf("unknown name: %q", code)
	}
}

func TestEveryRestartIsInTheAuditAcceptedOrNot(t *testing.T) {
	r := newSupportRig(t)
	ctx := context.Background()
	operator := "tg:" + r.inst // unique to this run: the log cannot be emptied
	ask := func() {
		_, _ = r.support.Restart(ctx, creatorv1.RestartRequest{Caller: r.monitor, Instance: r.inst, Operator: operator})
	}
	ask()
	ask() // too soon
	page, err := r.store.PanelAudit(ctx, creatorv1.PanelAuditRequest{Actor: operator, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) < 2 {
		t.Fatalf("audit = %+v", page.Items)
	}
	refused, accepted := page.Items[0], page.Items[1]
	for _, e := range page.Items[:2] {
		if e.Action != "bot.restart" || e.Target != r.inst {
			t.Fatalf("%+v", e)
		}
	}
	if !strings.Contains(string(accepted.After), `"accepted": true`) || !strings.Contains(string(refused.After), creatorv1.ReasonTooSoon) {
		t.Fatalf("after = %s then %s", accepted.After, refused.After)
	}
}

func TestNamesAreForOperatorsAndTheMonitor(t *testing.T) {
	r := newSupportRig(t)
	ctx := context.Background()
	if _, err := r.store.Pool().Exec(ctx, `update instances set username = 'myfilesbot'`); err != nil {
		t.Fatal(err)
	}
	got, err := r.support.Names(ctx, creatorv1.NamesRequest{Caller: r.monitor, Instances: []string{r.inst, "inst:none"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []creatorv1.InstanceName{{Instance: r.inst, Username: "myfilesbot", Owner: "7"}}
	if !slices.Equal(got.Items, want) {
		t.Fatalf("names %+v", got.Items)
	}
	customer := creatorv1.Caller{ServiceID: "creatorbot", ServiceKey: auth.ComputeServiceKey("secret", "creatorbot")}
	_, err = r.support.Names(ctx, creatorv1.NamesRequest{Caller: customer, Instances: []string{r.inst}})
	if code, _ := faultOf(err); code != api.CodePermissionDenied {
		t.Fatalf("a customer's bot asked for owners: %v", err)
	}
	_, err = r.support.Names(ctx, creatorv1.NamesRequest{Caller: r.monitor, Instances: make([]string, creatorv1.MaxNames+1)})
	if code, _ := faultOf(err); code != api.CodeInvalidArgument {
		t.Fatalf("an unbounded read: %v", err)
	}
}
