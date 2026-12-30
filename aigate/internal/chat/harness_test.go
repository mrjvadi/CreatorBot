package chat_test

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/products/kit/pgstore/testdb"

	"github.com/mrjvadi/aigate/internal/chat"
	"github.com/mrjvadi/aigate/internal/fakes"
	"github.com/mrjvadi/aigate/internal/holds"
	"github.com/mrjvadi/aigate/internal/store"
	"github.com/mrjvadi/aigate/internal/upstream"
	"github.com/mrjvadi/aigate/migrations"
)

const (
	alice = "user:1"
	bob   = "user:2"
	ton   = int64(1_000_000_000)
)

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type world struct {
	t       *testing.T
	db      testdb.DB
	st      *store.Store
	wallet  *fakes.Wallet
	creator *fakes.Creator
	up      *fakes.Upstream
	logs    *safeBuffer
	offset  atomic.Int64
	svc     *chat.Service
	step    int64
	attempt time.Duration
	keys    map[string]string
}

func (w *world) now() time.Time {
	return time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC).Add(time.Duration(w.offset.Load()))
}

func (w *world) advance(d time.Duration) { w.offset.Add(int64(d)) }

// restart builds a fresh process over the same database: memory is gone.
func (w *world) restart() {
	log := slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	models := upstream.NewClient([]upstream.Endpoint{
		{Name: "or", Kind: upstream.KindOpenRouter, BaseURL: w.up.URL, APIKey: "sk-upstream-secret"},
		{Name: "9r", Kind: upstream.KindCompatible, BaseURL: w.up.URL, APIKey: "sk-router-secret"},
	}, w.attempt, time.Now)
	keeper := &holds.Keeper{Store: w.st, Wallet: w.wallet, Step: w.step, MaxAge: time.Hour, Now: w.now, Log: log}
	w.svc = chat.New(chat.Deps{Store: w.st, Creator: w.creator, Balances: w.wallet, Keeper: keeper,
		Upstream: models, HoldAge: time.Hour, Now: w.now, Log: log})
}

// settings: 1 TON = 2 USD, markup 1.5, a generous ceiling.
func defaults() aiv1.Settings {
	return aiv1.Settings{Enabled: true, MarkupBP: 15_000, RateNanoUSDPerTON: 2_000_000_000, RateTTLSeconds: 3600,
		PlatformDayCeilingNanoUSD: 100_000_000_000, RequestsPerMinute: 1000}
}

// model: 1 USD per million input tokens, 2 per million output.
func model(alias, up string) aiv1.Model {
	return aiv1.Model{Alias: alias, Upstream: up, Model: "vendor/m", InputNanoUSDPerMTok: 1_000_000_000,
		OutputNanoUSDPerMTok: 2_000_000_000, MaxOutputTokens: 1000, Enabled: true}
}

func newWorld(t *testing.T) *world {
	t.Helper()
	db := testdb.New(t, testdb.Spec{Product: "aigate", EnvOwner: "AIGATE_TEST_OWNER_DSN",
		AppRole: "aigate_app", FS: migrations.FS, ProbeTable: "settings"})
	st, err := store.Open(context.Background(), db.AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	w := &world{t: t, db: db, st: st, wallet: fakes.NewWallet(), creator: fakes.NewCreator(), up: fakes.NewUpstream(t),
		logs: &safeBuffer{}, step: ton / 10, attempt: 5 * time.Second, keys: map[string]string{}}
	w.restart()
	w.settings(defaults())
	w.save(model("fast", "or"))
	w.save(model("router", "9r"))
	w.bot("bot-a", alice)
	w.bot("bot-b", bob)
	w.wallet.Set(alice, 10*ton)
	w.wallet.Set(bob, 10*ton)
	return w
}

func (w *world) settings(v aiv1.Settings) {
	w.t.Helper()
	if err := w.st.SaveSettings(context.Background(), v, true, "operator:1", w.now()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) save(m aiv1.Model) {
	w.t.Helper()
	if err := w.st.SaveModel(context.Background(), m, "operator:1"); err != nil {
		w.t.Fatal(err)
	}
}

// bot registers an instance and switches AI on for it.
func (w *world) bot(id, owner string) {
	w.t.Helper()
	w.creator.Add(id, owner)
	r, err := w.svc.OwnerSet(context.Background(), aiv1.OwnerSetRequest{Owner: aiv1.Owner{Instance: id, User: owner}, Enabled: true})
	if err != nil || r.InstanceKey == "" {
		w.t.Fatal(err)
	}
	w.keys[id] = r.InstanceKey
}

func (w *world) auth(bot string) aiv1.InstanceAuth {
	return aiv1.InstanceAuth{Instance: bot, InstanceKey: w.keys[bot]}
}

func (w *world) request(bot, key string) aiv1.ChatRequest {
	return aiv1.ChatRequest{InstanceAuth: w.auth(bot), Key: key, Model: "fast",
		Messages: []aiv1.Message{{Role: aiv1.RoleUser, Content: "private-question"}}}
}

// ask runs a chat and delivers the reply, as the transport does.
func (w *world) ask(req aiv1.ChatRequest) (aiv1.ChatReply, error) {
	ctx := context.Background()
	d, err := w.svc.Chat(ctx, req)
	if err != nil {
		return aiv1.ChatReply{}, err
	}
	if err := d.Done(ctx, true); err != nil {
		w.t.Error(err)
	}
	return d.Reply, nil
}

func (w *world) must(req aiv1.ChatRequest) aiv1.ChatReply {
	w.t.Helper()
	r, err := w.ask(req)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

func (w *world) sweep() {
	w.t.Helper()
	if err := w.svc.Sweep(context.Background()); err != nil {
		w.t.Fatal(err)
	}
}

// settleAll ages every hold past its life and captures it.
func (w *world) settleAll() {
	w.t.Helper()
	w.advance(time.Hour + time.Minute)
	w.sweep()
}

func (w *world) query(sql string, args ...any) int64 {
	w.t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, w.db.OwnerDSN)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	var n int64
	if err := c.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) charged() int64 { return w.query(`select coalesce(sum(price),0)::bigint from ledger`) }
func (w *world) lost() int64    { return w.query(`select count(*) from ledger where kind='lost'`) }

func reason(err error) string { return errorsv1.Reason(err) }
