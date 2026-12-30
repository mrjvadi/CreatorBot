package outgoing_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/creator/internal/edges"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/notify"
	"github.com/mrjvadi/creator/internal/outgoing"
	"github.com/mrjvadi/creator/internal/store"
)

var start = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

type agents struct{ sent []agentv1.Egress }

func (a *agents) ReconfigureEgress(_ context.Context, _, _, _, _ string, e agentv1.Egress) error {
	a.sent = append(a.sent, e)
	return nil
}

type rig struct {
	t      *testing.T
	pool   *pgxpool.Pool
	store  *store.Store
	agents *agents
	svc    *outgoing.Service
	now    time.Time
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatal(err)
	}
}

func setup(t *testing.T) *rig {
	t.Helper()
	dsn := os.Getenv("CREATOR_TEST_DSN")
	if dsn == "" {
		t.Skip("CREATOR_TEST_DSN is not set")
	}
	ctx := context.Background()
	lock, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Exec(ctx, `select pg_advisory_lock(hashtext('creator-tests'))`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close(ctx) })
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r := &rig{t: t, pool: pool, store: store.FromPool(pool), agents: &agents{}, now: start}
	r.exec(`truncate instance_edges, edge_usage, edge_servers, edge_settings, instances, subscriptions, purchases, plans, product_versions, products, servers cascade`)
	r.exec(`insert into products (id, slug, title, created_at) values ('prod_v', 'vpn', 'VPN', now()), ('prod_u', 'uploader', 'Up', now())`)
	r.exec(`insert into product_versions (id, product_id, version, artifact_ref, released) values
		('ver_new', 'prod_v', '0.5.0', 'r/v@sha256:1', true), ('ver_old', 'prod_v', '0.4.0', 'r/v@sha256:2', true),
		('ver_u', 'prod_u', '9.0.0', 'r/u@sha256:1', true)`)
	r.exec(`insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days) values
		('plan_v', 'prod_v', 'ver_new', 'V', 1, 'TON', 30), ('plan_u', 'prod_u', 'ver_u', 'U', 1, 'TON', 30)`)
	r.exec(`insert into servers (id, capacity, memory_free_mb, last_seen) values ('srv_1', 10, 1000, now())`)
	// Ids above 2^31: owners are Telegram ids.
	for _, b := range []struct{ id, product, version, plan string }{
		{"inst:a", "prod_v", "ver_new", "plan_v"}, {"inst:b", "prod_v", "ver_new", "plan_v"},
		{"inst:old", "prod_v", "ver_old", "plan_v"}, {"inst:up", "prod_u", "ver_u", "plan_u"},
	} {
		r.exec(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
			values ('sub:' || $1, 'user:5000000001', $2, $3, now(), now() + interval '30 days', now() + interval '30 days')`, b.id, b.plan, b.version)
		r.exec(`insert into instances (id, subscription_id, product_id, version_id, server_id, desired, observed, observed_at, title, username)
			values ($1, 'sub:' || $1, $2, $3, 'srv_1', 'running', 'running', now(), 'B', 'bot_' || replace($1, ':', '_'))`, b.id, b.product, b.version)
	}
	if _, err := r.store.EdgeSettings(ctx, edges.Settings{}); err != nil {
		t.Fatal(err)
	}
	r.svc, err = outgoing.New(r.store, r.agents, outgoing.Config{
		Key: []byte(strings.Repeat("k", 32)), ProxyURL: "http://cb-edged:8094", TelegramURL: "http://cb-tgproxy:8095",
		Products: []string{"vpn"}, MinVersion: "0.5.0", PublicURL: func(h string) string { return "https://" + h },
		Now: func() time.Time { return r.now },
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) edge(name, ip string, key byte) string {
	r.t.Helper()
	ctx := context.Background()
	id, err := r.store.AddEdge(ctx, name, "", ip, start)
	if err != nil {
		r.t.Fatal(err)
	}
	r.exec(`update edge_servers set public_key = $2, tunnel_port = 1, joined_at = $3 where id = $1`, id, string(key), start)
	r.seen(id)
	return id
}

func (r *rig) seen(id string) {
	r.t.Helper()
	if err := r.store.ReportEdge(context.Background(), edges.Status{ID: id, Alive: true}, r.now); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) tick() {
	r.t.Helper()
	if err := r.svc.Tick(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) exits() map[string]string {
	r.t.Helper()
	list, err := r.store.Exits(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	out := map[string]string{}
	for _, x := range list {
		out[x.Instance] = x.Edge
	}
	return out
}

// apply plays the agent: the container now runs what was last asked.
func (r *rig) apply(id, mark string) {
	r.t.Helper()
	if err := r.store.SetEgress(context.Background(), instance.ID("inst:"+id), mark); err != nil {
		r.t.Fatal(err)
	}
}

func TestTheSwitchChangesOneBotAtATimeAndOnlyThoseThatCan(t *testing.T) {
	r := setup(t)
	e1 := r.edge("a", "192.0.2.1", 'a')
	r.tick()
	if len(r.agents.sent) != 0 || len(r.exits()) != 0 {
		t.Fatal("something changed while the switch is off")
	}
	r.exec(`update edge_settings set requests_out_on = true`)
	r.tick()
	if got := r.exits(); len(got) != 2 || got["inst:a"] != e1 || got["inst:b"] != e1 {
		t.Fatalf("ties %v", got)
	}
	if len(r.agents.sent) != 1 || !r.agents.sent[0].Restricted {
		t.Fatalf("sent %+v", r.agents.sent)
	}
	r.tick()
	if len(r.agents.sent) != 2 {
		t.Fatalf("the second bot: %d", len(r.agents.sent))
	}
	r.tick()
	if len(r.agents.sent) != 2 {
		t.Fatal("sent again at once")
	}
	counts, err := r.svc.Counts(context.Background())
	if err != nil || counts.Pending != 2 || counts.TooOld != 1 || counts.Through != 0 {
		t.Fatalf("%+v %v", counts, err)
	}
	r.apply("a", r.agents.sent[0].Mark())
	r.apply("b", r.agents.sent[1].Mark())
	if counts, _ = r.svc.Counts(context.Background()); counts.Through != 2 || counts.Pending != 0 {
		t.Fatalf("%+v", counts)
	}

	r.exec(`update edge_settings set requests_out_on = false`)
	r.now = r.now.Add(time.Hour)
	r.tick()
	if len(r.exits()) != 2 {
		t.Fatal("a restricted bot lost its exit before it was changed back")
	}
	r.tick()
	if len(r.agents.sent) != 4 || r.agents.sent[2].Restricted || r.agents.sent[3].Restricted {
		t.Fatalf("sent %+v", r.agents.sent)
	}
	r.apply("a", "")
	r.apply("b", "")
	r.tick()
	if len(r.exits()) != 0 {
		t.Fatalf("ties left: %v", r.exits())
	}
}

func TestASilentEdgeLosesItsBotsUnlessTheyStay(t *testing.T) {
	r := setup(t)
	e1 := r.edge("a", "192.0.2.1", 'a')
	r.exec(`update edge_settings set requests_out_on = true`)
	r.tick()
	if err := r.store.SetStay(context.Background(), "inst:b", true); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(11 * time.Minute)
	e2 := r.edge("b", "192.0.2.2", 'b')
	r.tick()
	if got := r.exits(); got["inst:a"] != e2 || got["inst:b"] != e1 {
		t.Fatalf("ties %v", got)
	}
}

func TestANewBotStartsRestrictedOrNotAtAll(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if e, err := r.svc.ForProvision(ctx, "inst:n", "vpn", "0.5.0"); err != nil || e != nil {
		t.Fatalf("off: %v %v", e, err)
	}
	r.exec(`update edge_settings set requests_out_on = true`)
	// No edge at all: still restricted, with no exit until there is one.
	e, err := r.svc.ForProvision(ctx, "inst:n", "vpn", "0.5.0")
	if err != nil || e == nil || !e.Restricted || !strings.Contains(e.ProxyURL, "inst%3An:") {
		t.Fatalf("%+v %v", e, err)
	}
	for _, c := range []struct{ product, version string }{{"uploader", "9.0.0"}, {"vpn", "0.4.0"}} {
		if e, err := r.svc.ForProvision(ctx, "inst:x", c.product, c.version); err != nil || e != nil {
			t.Fatalf("%v: %v %v", c, e, err)
		}
	}
	// A tie without an instance is dropped after a day.
	r.now = time.Now().Add(48 * time.Hour)
	r.tick()
	var n int
	if err := r.pool.QueryRow(ctx, `select count(*) from instance_edges where instance_id = 'inst:n'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stray tie: %d %v", n, err)
	}
}

func TestTheOwnerIsToldAnAddressOnceAndOnlyWhenTheBotUsesIt(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.edge("a", "192.0.2.1", 'a')
	r.exec(`update edge_settings set requests_out_on = true`)
	r.tick()
	notices := notify.AddressPG{Pool: r.pool}
	if due, err := notices.Due(ctx, 10); err != nil || len(due) != 0 {
		t.Fatalf("before the container changed: %v %v", due, err)
	}
	r.apply("a", "restricted:1")
	due, err := notices.Due(ctx, 10)
	if err != nil || len(due) != 1 || due[0].Address != "192.0.2.1" || due[0].User != "user:5000000001" {
		t.Fatalf("%+v %v", due, err)
	}
	for i, want := range []bool{true, false} {
		if got, err := notices.Claim(ctx, due[0]); err != nil || got != want {
			t.Fatalf("claim %d: %v %v", i, got, err)
		}
	}
	if due, _ := notices.Due(ctx, 10); len(due) != 0 {
		t.Fatalf("told twice: %v", due)
	}
	r.exec(`update edge_servers set egress_ip = '192.0.2.9'`)
	if due, _ := notices.Due(ctx, 10); len(due) != 1 || due[0].Address != "192.0.2.9" {
		t.Fatalf("a new address: %v", due)
	}
}
