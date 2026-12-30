package promoplan

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/link"
	"github.com/mrjvadi/products/kit/memberlink/memberlinktest"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

func migration() fstest.MapFS {
	sql := `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'promoplantest_app') then create role promoplantest_app nologin; end if;
end $$;
create or replace function promoplantest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('promoplantest.instance', true), '') $$;
` + SchemaSQL("promoplantest_current_instance", "promoplantest_app")
	return fstest.MapFS{"0001_plans.sql": {Data: []byte(sql)}}
}

func newDB(t testing.TB) testdb.DB {
	t.Helper()
	return testdb.New(t, testdb.Spec{Product: "promoplantest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "promoplantest_app", FS: migration()})
}

func tenantPool(t testing.TB, db testdb.DB, instance string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "promoplantest.instance", IdentityFunc: "promoplantest_current_instance()", ID: instance, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// provider is a fake promo bot: it serves the plan it is told to, over the
// real bus with real signatures.
type provider struct {
	self  link.Self
	plan  atomic.Pointer[linkv1.Plan]
	asked atomic.Int32
	// lastRev is the revision the latest question carried.
	lastRev atomic.Int64
	stop    context.CancelFunc
	done    chan struct{}
	// reads is whether this promo bot knows promo.seen; an older one does not.
	reads atomic.Bool
	mu    sync.Mutex
	seen  []SeenBody
}

func (f *provider) sighted(_ context.Context, _ link.Pair, body []byte) (any, error) {
	if !f.reads.Load() {
		return nil, link.Errorf("unknown_op", "no such op")
	}
	var req SeenBody
	if err := linkv1.DecodeBody(body, &req); err != nil || req.Validate() != nil {
		return nil, link.Errorf("bad_request", "promo.seen")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, req)
	return nil, nil
}

func (f *provider) batches() []SeenBody {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]SeenBody{}, f.seen...)
}

func (f *provider) serve(_ context.Context, _ link.Pair, body []byte) (any, error) {
	var req linkv1.PlanRequest
	if err := linkv1.DecodeBody(body, &req); err != nil {
		return nil, link.Errorf("bad_request", "%v", err)
	}
	f.asked.Add(1)
	f.lastRev.Store(req.Rev)
	p := *f.plan.Load()
	if req.Rev == p.Rev {
		return linkv1.Plan{Rev: p.Rev, Unchanged: true, ValidUntil: p.ValidUntil}, nil
	}
	return p, nil
}

func (f *provider) halt() { f.stop(); <-f.done }

// rig is one consumer bot (real Postgres tenant) paired with a fake promo.
type rig struct {
	puller *Puller
	plans  *PGStore
	pairs  *memberlinktest.MemStore
	prov   *provider
	db     testdb.DB
	url    string
	clock  atomic.Pointer[time.Time]
	self   link.Self
	client *link.Client
}

func (r *rig) now() time.Time { return *r.clock.Load() }

func (r *rig) advance(d time.Duration) { n := r.now().Add(d); r.clock.Store(&n) }

var epoch = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC) // 12:30 Tehran, a Saturday

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{db: newDB(t), url: memberlinktest.NATS(t), pairs: memberlinktest.NewMemStore()}
	r.clock.Store(&epoch)
	r.plans = NewPGStore(tenantPool(t, r.db, "cons"))
	r.prov = &provider{self: link.Self{Address: link.AddressOf("promo-instance"), Product: ProductPromo, Username: func() string { return "promo_bot" }}}
	r.prov.plan.Store(&linkv1.Plan{})
	r.self = link.Self{Address: link.AddressOf("cons"), Product: "uploader", Username: func() string { return "up_bot" }}

	provStore := memberlinktest.NewMemStore()
	ctx := t.Context()
	_, in, err := provStore.Create(ctx, link.NewPair{Address: r.self.Address, Product: "uploader", Username: "up_bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.pairs.Put(ctx, link.NewPair{Address: r.prov.self.Address, Product: ProductPromo, Username: "promo_bot"}, in); err != nil {
		t.Fatal(err)
	}
	if _, err := provStore.Confirm(ctx, r.self.Address); err != nil {
		t.Fatal(err)
	}
	r.startProvider(t, provStore)
	r.client = link.NewClient(memberlinktest.Connect(t, r.url), r.self, r.pairs, memberlinktest.Quiet(), link.WithCallTimeout(300*time.Millisecond))
	r.puller = r.newPuller()
	return r
}

func (r *rig) newPuller() *Puller {
	return New(Config{Pairs: r.pairs, Caller: r.client, Plans: r.plans, Now: r.now, Log: memberlinktest.Quiet(), Every: 50 * time.Millisecond})
}

func (r *rig) startProvider(t *testing.T, store link.Store) {
	t.Helper()
	conn := memberlinktest.Connect(t, r.url)
	srv := link.NewServer(conn, r.prov.self, store, memberlinktest.Quiet())
	srv.Handle(linkv1.OpPromoPlan, r.prov.serve)
	srv.Handle(OpSeen, r.prov.sighted)
	ctx, cancel := context.WithCancel(t.Context())
	r.prov.stop, r.prov.done = cancel, make(chan struct{})
	go func() {
		defer close(r.prov.done)
		if err := srv.Start(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(r.prov.halt)
	for deadline := time.Now().Add(5 * time.Second); conn.NumSubscriptions() == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
	}
	_ = conn.Flush()
}

func btn(id, chat int64, prio int) linkv1.PlanButton {
	return linkv1.PlanButton{ID: id, ChatID: chat, Title: "T" + strings.Repeat("x", int(id)), URL: "https://t.me/c", Priority: prio}
}
