package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/panel/internal/console"
	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/nats-io/nats-server/v2/server"
)

// aiFake is creator plus aigate: user:100 owns "inst-c", whose bot is at botURL.
type aiFake struct {
	*fakeConsole
	botURL, product string

	mu       sync.Mutex
	enabled  bool
	limit    int64
	issued   int
	sets     []aiv1.OwnerSetRequest
	actors   []int64
	newRate  []bool
	setErr   func(aiv1.OwnerSetRequest) error
	readErr  error
	writeErr error
}

func (f *aiFake) Instance(_ context.Context, id, user string) (creatorv1.Instance, error) {
	if id != "inst-c" || user != "user:100" {
		return creatorv1.Instance{}, errorsv1.New(errorsv1.CodeNotFound, "instance: not found")
	}
	return creatorv1.Instance{ID: id, User: user, Product: f.product, AdminURL: f.botURL}, nil
}

func (f *aiFake) AIModels(_ context.Context, actor int64) (aiv1.ModelsReply, error) {
	f.actors = append(f.actors, actor)
	return aiv1.ModelsReply{}, f.readErr
}

func (f *aiFake) AIModelSave(_ context.Context, actor int64, m aiv1.Model) (aiv1.ModelsReply, error) {
	f.actors = append(f.actors, actor)
	return aiv1.ModelsReply{Models: []aiv1.Model{m}}, f.writeErr
}

func (f *aiFake) AISettings(context.Context, int64) (aiv1.SettingsReply, error) {
	return aiv1.SettingsReply{Settings: aiv1.Settings{MarkupBP: 13000, RateSetUnix: 5}}, f.readErr
}

func (f *aiFake) AISettingsSave(_ context.Context, actor int64, s aiv1.Settings, newRate bool) (aiv1.SettingsReply, error) {
	f.actors, f.newRate = append(f.actors, actor), append(f.newRate, newRate)
	return aiv1.SettingsReply{Settings: s}, f.writeErr
}

func (f *aiFake) AIUsage(_ context.Context, _ int64, days, limit int) (aiv1.UsageReply, error) {
	return aiv1.UsageReply{LostCalls: int64(days), Mismatches: int64(limit)}, f.readErr
}

func (f *aiFake) AIOwnerStatus(context.Context, aiv1.Owner) (aiv1.StatusReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return aiv1.StatusReply{Enabled: f.enabled, On: f.enabled, DailyLimitNano: f.limit, Balance: aiv1.BalanceOK}, f.readErr
}

func (f *aiFake) AIOwnerSet(_ context.Context, r aiv1.OwnerSetRequest) (aiv1.OwnerSetReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets = append(f.sets, r)
	if f.setErr != nil {
		if err := f.setErr(r); err != nil {
			return aiv1.OwnerSetReply{}, err
		}
	}
	f.enabled, f.limit = r.Enabled, r.DailyLimitNano
	out := aiv1.OwnerSetReply{Enabled: r.Enabled, DailyLimitNano: r.DailyLimitNano}
	if r.NewKey {
		f.issued++
		out.InstanceKey = "aik-secret-" + strings.Repeat("x", f.issued)
	}
	return out, nil
}

type gotKey struct{ method, path, identity, key string }

type fakeBot struct {
	mu     sync.Mutex
	status int
	got    []gotKey
	srv    *httptest.Server
}

func newFakeBot(t *testing.T) *fakeBot {
	t.Helper()
	b := &fakeBot{status: http.StatusNoContent}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Key string `json:"key"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.got = append(b.got, gotKey{r.Method, r.URL.Path, r.Header.Get(panelv1.HeaderIdentity), body.Key})
		if b.status == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(b.status)
		_, _ = w.Write(raw) // a bot that echoes must not reach the browser
	}))
	t.Cleanup(b.srv.Close)
	return b
}

type aiHarness struct {
	*harness
	ai   *aiFake
	bot  *fakeBot
	logs *bytes.Buffer
}

func newAIHarness(t *testing.T) aiHarness {
	t.Helper()
	h, fc, _ := consoleHarness(t)
	bot := newFakeBot(t)
	ai := &aiFake{fakeConsole: fc, botURL: bot.srv.URL, product: "shop"}
	logs := &bytes.Buffer{}
	h.h.cfg.Console, h.h.cfg.AIProducts = ai, []string{"shop"}
	h.h.log = slog.New(slog.NewTextHandler(logs, nil))
	return aiHarness{h, ai, bot, logs}
}

func (a aiHarness) switchAI(body string) *httptest.ResponseRecorder {
	return a.do("POST", "/api/instances/inst-c/ai", a.login(100), origin, body)
}

// noSecret fails if the instance key shows in an answer or the log.
func (a aiHarness) noSecret(w *httptest.ResponseRecorder) {
	a.t.Helper()
	if strings.Contains(w.Body.String(), "aik-secret") || strings.Contains(a.logs.String(), "aik-secret") {
		a.t.Fatalf("the key leaked: %s | %s", w.Body.String(), a.logs.String())
	}
}

// busConsole is the real NATS client with a fake creator, so "aigate is not
// running" is exactly what the broker reports.
type busConsole struct {
	*aiFake
	bus *console.Client
}

func (b busConsole) AIModels(ctx context.Context, actor int64) (aiv1.ModelsReply, error) {
	return b.bus.AIModels(ctx, actor)
}
func (b busConsole) AIModelSave(ctx context.Context, actor int64, m aiv1.Model) (aiv1.ModelsReply, error) {
	return b.bus.AIModelSave(ctx, actor, m)
}
func (b busConsole) AISettings(ctx context.Context, actor int64) (aiv1.SettingsReply, error) {
	return b.bus.AISettings(ctx, actor)
}
func (b busConsole) AISettingsSave(ctx context.Context, actor int64, s aiv1.Settings, n bool) (aiv1.SettingsReply, error) {
	return b.bus.AISettingsSave(ctx, actor, s, n)
}
func (b busConsole) AIUsage(ctx context.Context, actor int64, days, limit int) (aiv1.UsageReply, error) {
	return b.bus.AIUsage(ctx, actor, days, limit)
}
func (b busConsole) AIOwnerStatus(ctx context.Context, o aiv1.Owner) (aiv1.StatusReply, error) {
	return b.bus.AIOwnerStatus(ctx, o)
}
func (b busConsole) AIOwnerSet(ctx context.Context, r aiv1.OwnerSetRequest) (aiv1.OwnerSetReply, error) {
	return b.bus.AIOwnerSet(ctx, r)
}

func emptyBus(t *testing.T) *console.Client {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server did not start")
	}
	t.Cleanup(s.Shutdown)
	conn, err := natsx.Connect(s.ClientURL(), "hub-ai-test", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	c, err := console.New(conn, "panel", "key")
	if err != nil {
		t.Fatal(err)
	}
	return c
}
