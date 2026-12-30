package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/monitor/internal/collect"
	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/lang"
	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/testdb"
	"github.com/mrjvadi/monitor/internal/watch"
)

const secret = "test-master-secret"

// clock is the time every part of the monitor sees.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// chat is a fake Telegram: every message and its latest text.
type chat struct {
	sent  []string
	edits int
}

func (c *chat) Send(_ context.Context, _ int64, text string, _ *tg.InlineKeyboardMarkup) (int64, error) {
	c.sent = append(c.sent, text)
	return int64(len(c.sent)), nil
}

func (c *chat) Edit(_ context.Context, _, id int64, text string, _ *tg.InlineKeyboardMarkup) error {
	c.edits++
	c.sent[id-1] = text
	return nil
}

// agent is a fake agentd on the bus. It answers observe with what the test
// put in containers, again and again: the monitor must not count it twice.
type agent struct {
	mu         sync.Mutex
	containers []monitorv1.Container
	marks      map[string]time.Time
}

func (a *agent) set(cs ...monitorv1.Container) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.containers = cs
}

func (a *agent) observe(_ context.Context, body []byte) (any, error) {
	req, err := natsx.Decode[monitorv1.ObserveRequest](body)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.marks = req.Marks
	return errorsv1.Ok(monitorv1.ObserveReply{
		Server: "s1", Containers: a.containers, Disk: monitorv1.Disk{TotalMB: 100_000, FreeMB: 50_000},
	}), nil
}

type rig struct {
	t      *testing.T
	clock  *clock
	store  *store.Store
	bus    *natsx.Conn // the fake agent's and panel's connection
	agent  *agent
	chat   *chat
	w      *watch.Watcher
	health atomic.Int32
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func connect(t *testing.T, url, name string) *natsx.Conn {
	t.Helper()
	c, err := natsx.Connect(url, name, quiet(), natsx.WithTimeout(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ctx := context.Background()
	db := testdb.New(t)
	st, err := store.Open(ctx, db.AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	url := testdb.NATS(t)
	r := &rig{t: t, store: st, agent: &agent{}, chat: &chat{}, bus: connect(t, url, "test"),
		clock: &clock{t: time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)}} // before the digest hour
	r.health.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(int(r.health.Load())) }))
	t.Cleanup(srv.Close)
	if err := r.bus.QueueRespond(monitorv1.ObserveSubject("s1"), monitorv1.ObserveQueue, r.agent.observe); err != nil {
		t.Fatal(err)
	}

	cfg := config{Secret: secret, Owner: 42, Callers: []string{"panel"}}
	conn := connect(t, url, "monitord")
	w, err := wire(cfg, st, conn, quiet())
	if err != nil {
		t.Fatal(err)
	}
	w.Now, w.Collector.Now = r.clock.now, r.clock.now
	w.Targets = collect.Targets{"walletd": srv.URL}
	w.Every = watch.Intervals{Judge: time.Second}
	bundle, err := lang.New(quiet())
	if err != nil {
		t.Fatal(err)
	}
	w.Deliverer = &deliver.Deliverer{Store: st, Messenger: r.chat, Lang: bundle.Printer("fa"), Owner: 42, Log: quiet()}
	if err := subscribe(conn, cfg, st, w.Collector, quiet()); err != nil {
		t.Fatal(err)
	}
	r.w = w
	return r
}

// beat publishes a heartbeat and waits until the monitor has stored it.
func (r *rig) beat(instances ...agentv1.InstanceStatus) {
	r.t.Helper()
	hb := agentv1.Heartbeat{Server: "s1", At: r.clock.now(), MemTotalMB: 8000, MemAvailableMB: 4000, CPUCount: 4, Instances: instances}
	if err := r.bus.Publish(context.Background(), agentv1.SubjHeartbeat, hb); err != nil {
		r.t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		o := ask[monitorv1.Request, monitorv1.Overview](r, monitorv1.SubjOverview, monitorv1.Request{Caller: panel()})
		if len(o.Servers) == 1 && o.Servers[0].LastHeartbeat.Equal(r.clock.now()) && states(o, instances) {
			return
		}
	}
	r.t.Fatal("heartbeat not recorded")
}

func states(o monitorv1.Overview, want []agentv1.InstanceStatus) bool {
	got := map[string]string{}
	bots := 0
	for _, c := range o.Components {
		got[c.ID] = c.State
		if strings.HasPrefix(c.ID, "bot:") {
			bots++
		}
	}
	// A bot the heartbeat no longer names must be gone too: the server's time
	// is written before its instances are.
	if len(want) == 0 && bots > 0 {
		return false
	}
	for _, in := range want {
		if got["bot:"+in.Instance] != string(in.Observed) {
			return false
		}
	}
	return true
}

func (r *rig) pass() {
	r.t.Helper()
	if err := r.w.Pass(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func panel() agentv1.Caller {
	return agentv1.Caller{ServiceID: "panel", ServiceKey: servicekey.Derive(secret, "panel")}
}

func ask[Req, Res any](r *rig, subject string, req Req) Res {
	r.t.Helper()
	res, err := natsx.Request[Req, Res](context.Background(), r.bus, subject, req)
	if err != nil {
		r.t.Fatalf("%s: %v", subject, err)
	}
	return res
}

func running(id string) agentv1.InstanceStatus {
	return agentv1.InstanceStatus{Instance: id, Observed: agentv1.ObservedRunning}
}

func walletd(c *clock, events ...monitorv1.LogEvent) monitorv1.Container {
	return monitorv1.Container{Name: "cb-walletd", Kind: monitorv1.KindPlatform, State: "running",
		StartedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Mark: c.now(), Events: events}
}

func failure(at time.Time, msg string, n int) monitorv1.LogEvent {
	return monitorv1.LogEvent{Kind: monitorv1.EventError, Message: msg, Error: "no funds 12", Count: n, First: at, Last: at}
}

func only(t *testing.T, c *chat, parts ...string) {
	t.Helper()
	if len(c.sent) != 1 {
		t.Fatalf("%d messages: %q", len(c.sent), c.sent)
	}
	for _, p := range parts {
		if !strings.Contains(c.sent[0], p) {
			t.Fatalf("message lacks %q: %q", p, c.sent[0])
		}
	}
}

func (r *rig) groups(status monitorv1.ErrorStatus) []monitorv1.ErrorGroup {
	return ask[monitorv1.ListErrors, monitorv1.ErrorList](r, monitorv1.SubjErrors,
		monitorv1.ListErrors{Caller: panel(), Status: status}).Items
}

func TestAnErrorIsOneGroupOneMessageAndComesBackAfterBeingResolved(t *testing.T) {
	r := newRig(t)
	r.beat(running("a"))
	ev := failure(r.clock.now(), "transfer failed for <user>", 3)
	r.agent.set(walletd(r.clock, ev))
	r.pass()
	r.pass() // the same reply again
	only(t, r.chat, "خطای تازه", "walletd", "&lt;user&gt;", "تعداد: 3")
	g := r.groups(monitorv1.ErrorsOpen)
	if len(g) != 1 || g[0].Count != 3 || g[0].Source != "walletd" {
		t.Fatalf("%+v", g)
	}
	if r.agent.marks["cb-walletd"].IsZero() {
		t.Fatal("the agent was not told how far its log was recorded")
	}

	r.clock.add(10 * time.Second)
	r.beat(running("a"))
	ask[monitorv1.ErrorRef, monitorv1.ErrorGroup](r, monitorv1.SubjErrorResolve,
		monitorv1.ErrorRef{Caller: panel(), ID: g[0].ID, Operator: "op"})
	r.pass()
	only(t, r.chat, "علامت خورد")
	if r.chat.edits != 1 {
		t.Fatalf("%d edits", r.chat.edits)
	}

	r.clock.add(10 * time.Second)
	r.beat(running("a"))
	r.agent.set(walletd(r.clock, failure(r.clock.now(), "transfer failed for <user>", 1)))
	r.pass()
	g = r.groups(monitorv1.ErrorsOpen)
	if len(g) != 1 || g[0].Count != 4 || g[0].Reopened != 1 {
		t.Fatalf("%+v", g)
	}
	if len(r.chat.sent) != 2 {
		t.Fatalf("a returned error must be told again: %q", r.chat.sent)
	}
	d := ask[monitorv1.ErrorRef, monitorv1.ErrorDetail](r, monitorv1.SubjError, monitorv1.ErrorRef{Caller: panel(), ID: g[0].ID})
	if len(d.Samples) != 2 || len(d.Sources) != 1 || d.Sources[0].Count != 4 {
		t.Fatalf("%+v", d)
	}
}

func TestASilentAgentIsOneMessageAndItsBotsSayNothing(t *testing.T) {
	r := newRig(t)
	ids := []agentv1.InstanceStatus{running("a"), running("b"), running("c")}
	r.beat(ids...)
	r.pass()
	for i := range ids {
		ids[i].Observed, ids[i].Reason = agentv1.ObservedFailed, "health"
	}
	r.beat(ids...)
	r.clock.add(2 * time.Minute) // the agent falls silent before the next look
	r.pass()
	only(t, r.chat, "ساکت شده", "s1")

	r.beat(ids...)
	r.pass()
	if len(r.chat.sent) != 4 || !strings.Contains(r.chat.sent[0], "برطرف شد") {
		t.Fatalf("%q", r.chat.sent)
	}
}

func TestAServiceDownIsToldOnceAndEditedWhenItRecovers(t *testing.T) {
	r := newRig(t)
	r.health.Store(http.StatusServiceUnavailable)
	r.pass()
	if len(r.chat.sent) != 0 {
		t.Fatalf("alerted at once: %q", r.chat.sent)
	}
	for range 3 {
		r.clock.add(time.Minute)
		r.pass()
	}
	only(t, r.chat, "walletd", "پاسخ سلامت")
	r.health.Store(http.StatusOK)
	r.clock.add(time.Minute)
	r.pass()
	only(t, r.chat, "برطرف شد")
}

func TestARestartLoopAlertsAndIsAnErrorEvenWithNoLog(t *testing.T) {
	r := newRig(t)
	r.beat(running("a"))
	c := walletd(r.clock)
	r.agent.set(c)
	r.pass()
	for i := range 3 {
		r.clock.add(20 * time.Second)
		r.beat(running("a"))
		c.Restarts, c.StartedAt = i+1, r.clock.now()
		r.agent.set(c)
		r.pass()
	}
	all := strings.Join(r.chat.sent, "\n")
	if !strings.Contains(all, "پشت‌سرهم") || !strings.Contains(all, "3 بار") {
		t.Fatalf("%q", r.chat.sent)
	}
	g := r.groups(monitorv1.ErrorsAll)
	if len(g) != 1 || g[0].Kind != store.EventExit || g[0].Count != 3 {
		t.Fatalf("%+v", g)
	}
}

func TestABotsPageShowsItsErrorsAndUnknownUsers(t *testing.T) {
	r := newRig(t)
	r.beat(running("inst:a"))
	r.agent.set(monitorv1.Container{Name: "inst-0123456789abcdef01234567", Kind: monitorv1.KindInstance, Instance: "inst:a",
		Product: "uploader", Version: "1.2.0", State: "running", Mark: r.clock.now(),
		Events: []monitorv1.LogEvent{failure(r.clock.now(), "send failed", 2)}})
	r.pass()
	b := ask[monitorv1.BotRef, monitorv1.Bot](r, monitorv1.SubjBot, monitorv1.BotRef{Caller: panel(), Instance: "inst:a"})
	if b.Component.Product != "uploader" || b.Component.Version != "1.2.0" || b.Users != nil ||
		len(b.Errors) != 1 || b.Errors[0].Source != "uploader" || b.Errors[0].Bots != 1 || b.Errors[0].Versions[0] != "1.2.0" {
		t.Fatalf("%+v", b)
	}
	// What the bot says its user count is reaches the page on the next look.
	n := 42
	r.agent.set(monitorv1.Container{Name: "inst-0123456789abcdef01234567", Kind: monitorv1.KindInstance, Instance: "inst:a",
		Product: "uploader", Version: "1.2.0", State: "running", Mark: r.clock.now(), Users: &n})
	r.clock.add(time.Minute)
	r.beat(running("inst:a"))
	r.pass()
	if b = ask[monitorv1.BotRef, monitorv1.Bot](r, monitorv1.SubjBot, monitorv1.BotRef{Caller: panel(), Instance: "inst:a"}); b.Users == nil || *b.Users != 42 {
		t.Fatalf("users = %v", b.Users)
	}

	// A torn-down bot leaves the overview and raises nothing.
	r.clock.add(time.Second)
	r.beat()
	o := ask[monitorv1.Request, monitorv1.Overview](r, monitorv1.SubjOverview, monitorv1.Request{Caller: panel()})
	for _, c := range o.Components {
		if c.ID == "bot:inst:a" {
			t.Fatalf("still listed: %+v", c)
		}
	}
}

func TestMuteAckAndSwitches(t *testing.T) {
	r := newRig(t)
	r.beat(agentv1.InstanceStatus{Instance: "a", Observed: agentv1.ObservedFailed})
	r.pass()
	list := ask[monitorv1.ListAlerts, monitorv1.AlertList](r, monitorv1.SubjAlerts, monitorv1.ListAlerts{Caller: panel(), OpenOnly: true})
	if list.Total != 1 {
		t.Fatalf("%+v", list)
	}
	ref := monitorv1.AlertRef{Caller: panel(), ID: list.Items[0].ID, Operator: "op"}
	ask[monitorv1.AlertRef, monitorv1.Alert](r, monitorv1.SubjAlertAck, ref)
	r.pass()
	only(t, r.chat, "دیده شد")
	ask[monitorv1.MuteAlert, monitorv1.Alert](r, monitorv1.SubjAlertMute, monitorv1.MuteAlert{AlertRef: ref, Hours: 1})
	r.pass()
	only(t, r.chat, "ساکت تا")

	// Recovering and failing again within the mute sends nothing new.
	for _, state := range []agentv1.Observed{agentv1.ObservedRunning, agentv1.ObservedFailed} {
		r.clock.add(time.Second)
		r.beat(agentv1.InstanceStatus{Instance: "a", Observed: state})
		r.pass()
	}
	if len(r.chat.sent) != 1 {
		t.Fatalf("muted problem told again: %q", r.chat.sent)
	}
	// The panel still shows it.
	open := ask[monitorv1.ListAlerts, monitorv1.AlertList](r, monitorv1.SubjAlerts, monitorv1.ListAlerts{Caller: panel(), OpenOnly: true})
	if open.Total != 1 {
		t.Fatalf("%+v", open)
	}

	ask[monitorv1.SetSetting, monitorv1.Settings](r, monitorv1.SubjSettingsSet,
		monitorv1.SetSetting{Caller: panel(), Operator: "op", Key: "monitoring", On: false})
	r.clock.add(time.Hour * 2)
	r.pass()
	if len(r.chat.sent) != 1 {
		t.Fatalf("monitoring is off: %q", r.chat.sent)
	}
}

func TestPeopleAreSetAndTheDigestGoesOnceADay(t *testing.T) {
	r := newRig(t)
	ask[monitorv1.SetRecipients, monitorv1.Recipients](r, monitorv1.SubjRecipientsSet, monitorv1.SetRecipients{
		Caller: panel(), Operator: "op", Recipients: monitorv1.Recipients{Chats: []int64{-100}, Allowed: []int64{7}}})
	got := ask[monitorv1.Request, monitorv1.Recipients](r, monitorv1.SubjRecipients, monitorv1.Request{Caller: panel()})
	if len(got.Chats) != 1 || got.Chats[0] != -100 || len(got.Allowed) != 1 {
		t.Fatalf("%+v", got)
	}
	r.clock.add(3 * time.Hour) // 09:30 in Tehran
	r.beat(running("a"))
	r.pass()
	r.pass()
	only(t, r.chat, "خلاصهٔ روزانه", "1")
}

func TestThePanelForgetsAServiceThatIsGoneAndReadsTheActions(t *testing.T) {
	r := newRig(t)
	forget := func() error {
		_, err := natsx.Request[monitorv1.Forget, monitorv1.Forgotten](context.Background(), r.bus, monitorv1.SubjForget,
			monitorv1.Forget{Caller: panel(), Operator: "user:42", Name: "walletd"})
		return err
	}
	r.pass()
	if err := forget(); errorsv1.CodeOf(err) != errorsv1.CodeFailedPrecondition {
		t.Fatalf("a running service was forgotten: %v", err)
	}
	r.health.Store(http.StatusServiceUnavailable)
	r.pass()
	if err := forget(); err != nil {
		t.Fatal(err)
	}
	if err := forget(); errorsv1.CodeOf(err) != errorsv1.CodeNotFound {
		t.Fatalf("forgotten twice: %v", err)
	}
	got := ask[monitorv1.ListActions, monitorv1.ActionList](r, monitorv1.SubjActions, monitorv1.ListActions{Caller: panel()})
	if got.Items == nil || got.More {
		t.Fatalf("actions: %+v", got)
	}
}

func TestOnlyThePanelWithItsKeyIsAnswered(t *testing.T) {
	r := newRig(t)
	for name, c := range map[string]agentv1.Caller{
		"no key":    {ServiceID: "panel", ServiceKey: "wrong"},
		"other":     {ServiceID: "creator", ServiceKey: servicekey.Derive(secret, "creator")},
		"anonymous": {},
	} {
		for _, subject := range monitorv1.AllSubjects() {
			_, err := natsx.Request[map[string]any, map[string]any](context.Background(), r.bus, subject,
				map[string]any{"caller": c, "operator": "op", "id": 1, "key": "monitoring"})
			if errorsv1.CodeOf(err) != errorsv1.CodePermissionDenied {
				t.Errorf("%s on %s: %v", name, subject, err)
			}
		}
	}
}

func TestWithoutABotTokenAlertsAreRecordedAndNothingIsSent(t *testing.T) {
	db := testdb.New(t)
	st, err := store.Open(context.Background(), db.AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	w, err := wire(config{Secret: secret}, st, connect(t, testdb.NATS(t), "monitord"), quiet())
	if err != nil {
		t.Fatal(err)
	}
	if w.Deliverer != nil {
		t.Fatal("a messenger without a token")
	}
	now := time.Now()
	w.Every = watch.Intervals{Judge: time.Second}
	w.Targets = collect.Targets{"walletd": "http://127.0.0.1:1/healthz"}
	w.Now = func() time.Time { return now }
	w.Collector.Now = w.Now
	for range 3 {
		if err := w.Pass(context.Background()); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	list, err := st.Alerts(context.Background(), true, 10, 0)
	if err != nil || list.Total != 1 {
		t.Fatalf("%+v %v", list, err)
	}
}
