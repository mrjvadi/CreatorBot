package domains_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/saga"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// The service against the real store, the real saga and a fake DNS, agent and
// wallet: the lifecycle, the canonical host and the edge's answers are
// properties of rows in Postgres as much as of Go.

var start = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type okWallet struct{}

func (okWallet) PlaceHold(context.Context, string, string, string, moneyv1.Positive) error {
	return nil
}
func (okWallet) Capture(context.Context, string, string, string, moneyv1.Positive) error { return nil }
func (okWallet) Release(context.Context, string, string) error                           { return nil }

type provCall struct {
	key string
	req purchase.ProvisionRequest
}

// prov records every provision it is sent. loseReplies makes it accept the
// request and then report an error, as a NATS reply that never arrived does.
type prov struct {
	mu          sync.Mutex
	calls       []provCall
	created     map[string]bool
	loseReplies int
	noUpstream  bool // the product has no public surface
}

func (p *prov) Provision(_ context.Context, key string, req purchase.ProvisionRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, provCall{key, req})
	p.created[req.InstanceID] = true
	if p.loseReplies > 0 {
		p.loseReplies--
		return errors.New("reply lost")
	}
	return nil
}
func (p *prov) Teardown(context.Context, string, string, string) error { return nil }
func (p *prov) Status(_ context.Context, _, id string) (purchase.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.created[id] {
		return purchase.Status{Observed: instance.ObservedUnknown}, nil
	}
	st := purchase.Status{Observed: instance.ObservedRunning}
	if !p.noUpstream {
		st.PublicUpstream = "http://inst-" + id[len(id)-6:] + ":8082"
	}
	return st, nil
}

type reconfCall struct{ key, server, instance, url string }

type reconf struct {
	mu    sync.Mutex
	calls []reconfCall
	fail  int // fail this many calls, then succeed
}

func (r *reconf) Reconfigure(_ context.Context, key, server, inst, url string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail > 0 {
		r.fail--
		return errors.New("agent unreachable")
	}
	r.calls = append(r.calls, reconfCall{key, server, inst, url})
	return nil
}
func (r *reconf) sent() []reconfCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]reconfCall(nil), r.calls...)
}

type rig struct {
	t      *testing.T
	store  *store.Store
	prov   *prov
	reconf *reconf
	dns    *fakeResolver
	svc    *domains.Service
	runner *saga.Runner
	salt   []byte
	now    time.Time
	offer  catalog.Offer
}

const botsDomain = "examplebots.com"

func domainConfig() domains.Config {
	return domains.Config{
		BotsDomain: botsDomain, PanelDomain: "panel.example.com", Products: domains.Products{"vpn"},
		EdgeIPs: []string{"203.0.113.10"},
	}
}

func setup(t *testing.T, bots string) *rig {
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
	if _, err := pool.Exec(ctx, `truncate instances, subscriptions, purchases, plans, product_versions, products, servers, topups cascade`); err != nil {
		t.Fatal(err)
	}
	s := store.FromPool(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveProduct(ctx, catalog.Product{ID: "prod_1", Slug: "vpn", Title: "VPN", CreatedAt: start}))
	must(s.SaveVersion(ctx, catalog.ProductVersion{ID: "ver_1", Product: "prod_1", Version: "1.0.0", ArtifactRef: "r/v@sha256:1", Released: true, CreatedAt: start}))
	must(s.SavePlan(ctx, catalog.Plan{ID: "plan_free", Product: "prod_1", Version: "ver_1", Title: "Free", Free: true, Term: catalog.Term{Days: 30}, Renewable: true, CreatedAt: start}))
	must(s.SaveServer(ctx, placement.Server{ID: "srv_1", Capacity: 50, MemoryFreeMB: 8192, LastSeen: start, Images: []string{"r/v@sha256:1"}}))

	r := &rig{
		t: t, store: s, prov: &prov{created: map[string]bool{}}, reconf: &reconf{},
		dns: newResolver("fake"), salt: []byte("test-salt"), now: start,
	}
	clock := func() time.Time { return r.now }
	r.runner = r.newRunner(bots, r.salt)
	r.svc, err = domains.New(s, checkerOf(r.dns), r.reconf, clock, domainConfig(), quiet())
	must(err)
	if bots == "" {
		cfg := domainConfig()
		cfg.BotsDomain = ""
		r.svc, err = domains.New(s, checkerOf(r.dns), r.reconf, clock, cfg, quiet())
		must(err)
	}
	offer, err := s.Offer(ctx, "plan_free")
	must(err)
	r.offer = offer
	return r
}

// withCap rebuilds the service with another per-instance cap.
func (r *rig) withCap(n int) {
	r.t.Helper()
	cfg := domainConfig()
	cfg.PerInstance = n
	svc, err := domains.New(r.store, checkerOf(r.dns), r.reconf, func() time.Time { return r.now }, cfg, quiet())
	if err != nil {
		r.t.Fatal(err)
	}
	r.svc = svc
}

func (r *rig) newRunner(bots string, salt []byte) *saga.Runner {
	run, err := saga.New(r.store, okWallet{}, r.prov, func() time.Time { return r.now },
		saga.Config{Revenue: "system:revenue", BotsDomain: bots, DomainSalt: salt, DomainProducts: domains.Products{"vpn"}}, quiet())
	if err != nil {
		r.t.Fatal(err)
	}
	return run
}

// buy takes a free purchase to completion and returns its instance id.
func (r *rig) buy(id string, user string) string {
	r.t.Helper()
	ctx := context.Background()
	p, err := purchase.New(purchase.ID(id), subscription.UserID("user:"+user), r.offer, r.now)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.store.Begin(ctx, p); err != nil {
		r.t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if _, err := r.runner.Sweep(ctx, 10); err != nil {
			r.t.Fatal(err)
		}
	}
	done, err := r.store.Purchase(ctx, p.ID)
	if err != nil || done.State != purchase.StateCompleted {
		r.t.Fatalf("purchase %s did not complete: %+v %v", id, done, err)
	}
	return done.Instance
}

// live is buy plus a heartbeat that reports the public upstream, as an agent
// does, so the instance can be reconfigured and routed to.
func (r *rig) live(id, user string) string {
	r.t.Helper()
	inst := r.buy(id, user)
	if err := r.store.SetPublicUpstream(context.Background(), instance.ID(inst), "http://inst-"+id+":8082"); err != nil {
		r.t.Fatal(err)
	}
	return inst
}

// setDNS publishes the records of a fully set up host.
func (r *rig) publishTXT(d domains.Domain) {
	r.dns.txt[domains.VerifyPrefix+d.Host] = []string{d.TXTValue}
}
func (r *rig) pointAtEdge(host string) { r.dns.cname[host] = "edge." + botsDomain + "." }
func (r *rig) unpoint(host string)     { delete(r.dns.cname, host); delete(r.dns.addrs, host) }

func (r *rig) domain(host string) domains.Domain {
	r.t.Helper()
	d, err := r.store.Domain(context.Background(), host)
	if err != nil {
		r.t.Fatalf("domain %s: %v", host, err)
	}
	return d
}

func (r *rig) canonical(inst string) string {
	r.t.Helper()
	list, err := r.store.Domains(context.Background(), inst)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, d := range list {
		if d.Canonical {
			out = append(out, d.Host)
		}
	}
	if len(out) != 1 {
		r.t.Fatalf("an instance must have exactly one canonical host, has %v", out)
	}
	return out[0]
}

func refusalReason(err error) string {
	var rf *domains.Refusal
	if errors.As(err, &rf) {
		return rf.Reason
	}
	return fmt.Sprint("not a refusal: ", err)
}

// ── the default subdomain ──────────────────────────────────────────────────

func TestTheDefaultHostIsMintedWithThePurchaseAndSentToTheAgent(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.buy("buy_1", "1")

	want := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	if len(r.prov.calls) != 1 || r.prov.calls[0].req.PublicURL != "https://"+want {
		t.Fatalf("provision calls: %+v (want PublicURL https://%s)", r.prov.calls, want)
	}
	list, err := r.store.Domains(ctx, inst)
	if err != nil || len(list) != 1 {
		t.Fatalf("domains: %+v %v", list, err)
	}
	d := list[0]
	if d.Host != want || d.Kind != domains.KindDefault || d.State != domains.StateActive || !d.Canonical || d.TXTValue != "" {
		t.Fatalf("default domain: %+v", d)
	}
	if o, err := r.store.Owned(ctx, instance.ID(inst)); err != nil || o.PublicHost != want {
		t.Fatalf("the instance view's host: %+v %v", o.PublicHost, err)
	}
	// A different purchase gets a different host.
	other := r.buy("buy_2", "2")
	if r.canonical(other) == want {
		t.Fatal("two instances share a default host")
	}
}

func TestAResumedSagaSendsTheIdenticalProvisionRequest(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	r.prov.loseReplies = 1 // the request arrives, the reply does not

	p, err := purchase.New("buy_1", "user:1", r.offer, r.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	_, _ = r.runner.Sweep(ctx, 10) // requested -> held
	_, _ = r.runner.Sweep(ctx, 10) // held -> provisioning; the reply is lost

	// A restarted process: a brand-new runner with the same configuration.
	r.runner = r.newRunner(botsDomain, r.salt)
	for i := 0; i < 3; i++ {
		_, _ = r.runner.Sweep(ctx, 10)
	}
	// The agent got the request although the reply was lost, so the new runner
	// finds the instance running and completes; whatever it sent, if anything,
	// is identical to the first request.
	if len(r.prov.calls) < 1 {
		t.Fatal("nothing was sent")
	}
	first := r.prov.calls[0]
	if first.req.PublicURL == "" {
		t.Fatal("the first request carried no public URL")
	}
	for i, c := range r.prov.calls {
		if !reflect.DeepEqual(c, first) {
			t.Fatalf("send #%d differs from the first:\n%+v\n%+v", i, c, first)
		}
	}
	done, _ := r.store.Purchase(ctx, "buy_1")
	if done.State != purchase.StateCompleted {
		t.Fatalf("not completed: %+v", done)
	}
	host := r.canonical(done.Instance)
	if first.req.PublicURL != "https://"+host {
		t.Fatalf("the URL sent (%s) is not the host recorded (%s)", first.req.PublicURL, host)
	}
}

func TestTheSameRequestIsResentWhenTheProvisionerForgotIt(t *testing.T) {
	// Status "unknown" is what a provisioner that never got the request says;
	// the saga then sends the request again, and it must be byte-identical.
	r := setup(t, botsDomain)
	ctx := context.Background()
	p, _ := purchase.New("buy_1", "user:1", r.offer, r.now)
	if err := r.store.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	_, _ = r.runner.Sweep(ctx, 10)
	_, _ = r.runner.Sweep(ctx, 10)
	r.prov.mu.Lock()
	r.prov.created = map[string]bool{} // forgotten
	r.prov.mu.Unlock()
	r.runner = r.newRunner(botsDomain, r.salt)
	_, _ = r.runner.Sweep(ctx, 10) // settle: unknown -> ask again
	if len(r.prov.calls) != 2 {
		t.Fatalf("want two sends, got %d", len(r.prov.calls))
	}
	if !reflect.DeepEqual(r.prov.calls[0], r.prov.calls[1]) {
		t.Fatalf("the resend differs:\n%+v\n%+v", r.prov.calls[0], r.prov.calls[1])
	}
}

func TestWithoutABotsDomainNothingIsMintedAndTheFeatureIsOff(t *testing.T) {
	r := setup(t, "")
	ctx := context.Background()
	inst := r.buy("buy_1", "1")

	if r.prov.calls[0].req.PublicURL != "" {
		t.Fatalf("a public URL was sent with the feature off: %q", r.prov.calls[0].req.PublicURL)
	}
	if list, _ := r.store.Domains(ctx, inst); len(list) != 0 {
		t.Fatalf("domains exist with the feature off: %+v", list)
	}
	if r.svc.Enabled() {
		t.Fatal("the service says it is on")
	}
	if _, err := r.svc.Add(ctx, inst, "vpn.customer.com"); refusalReason(err) != domains.ReasonDisabled {
		t.Fatalf("add: %v", err)
	}
	if _, err := r.svc.Verify(ctx, inst, "vpn.customer.com"); refusalReason(err) != domains.ReasonDisabled {
		t.Fatalf("verify: %v", err)
	}
	if _, err := r.svc.Remove(ctx, inst, "vpn.customer.com"); refusalReason(err) != domains.ReasonDisabled {
		t.Fatalf("remove: %v", err)
	}
	if list, err := r.svc.List(ctx, inst); err != nil || len(list) != 0 {
		t.Fatalf("list: %v %v", list, err)
	}
	if r.svc.Allow(ctx, "anything.examplebots.com") {
		t.Fatal("allowed with the feature off")
	}
	if rt, err := r.svc.Route(ctx, "anything.examplebots.com"); err != nil || rt.Found {
		t.Fatalf("route: %+v %v", rt, err)
	}
	if n, err := r.svc.Recheck(ctx, 10); err != nil || n != 0 {
		t.Fatalf("recheck: %d %v", n, err)
	}
	if o, _ := r.store.Owned(ctx, instance.ID(inst)); o.PublicHost != "" {
		t.Fatalf("public host with the feature off: %q", o.PublicHost)
	}
}

// ── adding ─────────────────────────────────────────────────────────────────

func TestAddingCreatesAPendingDomainWithAToken(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")

	d, err := r.svc.Add(ctx, inst, " VPN.Customer.com. ")
	if err != nil {
		t.Fatal(err)
	}
	if d.Host != "vpn.customer.com" || d.State != domains.StatePending || d.Kind != domains.KindCustom ||
		d.Canonical || !strings.HasPrefix(d.TXTValue, "pv1-") || len(d.TXTValue) != 30 || d.Instance != inst {
		t.Fatalf("added: %+v", d)
	}
	if r.svc.EdgeTarget() != "edge."+botsDomain {
		t.Fatalf("edge target %q", r.svc.EdgeTarget())
	}
	// The default stays canonical until the custom domain is active.
	if r.canonical(inst) != domains.DefaultHost(r.salt, "buy_1", botsDomain) {
		t.Fatal("a pending domain became canonical")
	}
}

func TestAddingRefusesWhatThePolicyForbids(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	for host, reason := range map[string]string{
		"*.customer.com":             domains.ReasonNotAllowed,
		"203.0.113.10":               domains.ReasonNotAllowed,
		"localhost":                  domains.ReasonInvalidHost,
		"münchen.de":                 domains.ReasonInvalidHost,
		botsDomain:                   domains.ReasonNotAllowed,
		"x." + botsDomain:            domains.ReasonNotAllowed,
		"edge." + botsDomain:         domains.ReasonNotAllowed,
		"panel.example.com":          domains.ReasonNotAllowed,
		"deep.sub.panel.example.com": domains.ReasonNotAllowed,
	} {
		if _, err := r.svc.Add(ctx, inst, host); refusalReason(err) != reason {
			t.Errorf("%q: want %s, got %v", host, reason, err)
		}
	}
	if list, _ := r.store.Domains(ctx, inst); len(list) != 1 {
		t.Fatalf("a refused host was stored: %+v", list)
	}
}

func TestAHostBelongsToOneInstanceAtATime(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	a := r.live("buy_1", "1")
	b := r.live("buy_2", "2")

	if _, err := r.svc.Add(ctx, a, "vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Add(ctx, b, "VPN.customer.com"); refusalReason(err) != domains.ReasonTaken {
		t.Fatalf("another instance took the host: %v", err)
	}
	if _, err := r.svc.Add(ctx, a, "vpn.customer.com"); refusalReason(err) != domains.ReasonAlreadyAdded {
		t.Fatalf("the same instance added it twice: %v", err)
	}
	// Even at the database: a second live row for the host is impossible.
	if _, err := r.store.AddCustom(ctx, b, "vpn.customer.com", "pv1-x", 3, r.now); !errors.Is(err, domains.ErrTaken) {
		t.Fatalf("the unique index let it through: %v", err)
	}

	// Once removed it can be added again, by anyone, with a fresh token.
	old := r.domain("vpn.customer.com")
	if _, err := r.svc.Remove(ctx, a, "vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	d, err := r.svc.Add(ctx, b, "vpn.customer.com")
	if err != nil {
		t.Fatalf("re-adding a removed host: %v", err)
	}
	if d.Instance != b || d.TXTValue == old.TXTValue {
		t.Fatalf("re-added: %+v (old token %s)", d, old.TXTValue)
	}
	// The history is kept: two rows for the host, one live.
	var rows, live int
	if err := r.store.Pool().QueryRow(ctx,
		`select count(*), count(*) filter (where state <> 'removed') from instance_domains where host = 'vpn.customer.com'`).
		Scan(&rows, &live); err != nil || rows != 2 || live != 1 {
		t.Fatalf("history: %d rows, %d live, %v", rows, live, err)
	}
}

func TestACapLimitsCustomDomainsPerInstance(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	other := r.live("buy_2", "2")
	for _, h := range []string{"a.customer.com", "b.customer.com", "c.customer.com"} {
		if _, err := r.svc.Add(ctx, inst, h); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.svc.Add(ctx, inst, "d.customer.com"); refusalReason(err) != domains.ReasonLimit {
		t.Fatalf("the fourth was accepted: %v", err)
	}
	if _, err := r.svc.Add(ctx, other, "d.customer.com"); err != nil {
		t.Fatalf("another instance is affected by the cap: %v", err)
	}
	// Removing one frees a place.
	if _, err := r.svc.Remove(ctx, inst, "a.customer.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Add(ctx, inst, "e.customer.com"); err != nil {
		t.Fatalf("no room after a removal: %v", err)
	}
}

func TestOnlyTheInstancesOwnHostsAreVisibleToIt(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	a := r.live("buy_1", "1")
	b := r.live("buy_2", "2")
	if _, err := r.svc.Add(ctx, a, "vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	for name, fn := range map[string]func() error{
		"verify": func() error { _, err := r.svc.Verify(ctx, b, "vpn.customer.com"); return err },
		"remove": func() error { _, err := r.svc.Remove(ctx, b, "vpn.customer.com"); return err },
	} {
		err := fn()
		var rf *domains.Refusal
		if !errors.As(err, &rf) || !rf.NotFound || rf.Reason != domains.ReasonUnknownHost {
			t.Errorf("%s of another instance's host: %v", name, err)
		}
	}
	if list, _ := r.svc.List(ctx, b); len(list) != 1 || list[0].Kind != domains.KindDefault {
		t.Fatalf("b sees %+v", list)
	}
}

func TestADefaultHostCannotBeRemoved(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.buy("buy_1", "1")
	host := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	if _, err := r.svc.Remove(ctx, inst, host); refusalReason(err) != domains.ReasonDefaultKept {
		t.Fatalf("removing the default: %v", err)
	}
	if d := r.domain(host); d.State != domains.StateActive || !d.Canonical {
		t.Fatalf("default after the attempt: %+v", d)
	}
	// Verifying a default host is a no-op, not an error.
	if d, err := r.svc.Verify(ctx, inst, host); err != nil || d.State != domains.StateActive {
		t.Fatalf("verify default: %+v %v", d, err)
	}
}

// ── the lifecycle ──────────────────────────────────────────────────────────

func TestADomainWalksFromPendingToActiveAndBack(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	const host = "vpn.customer.com"
	d, err := r.svc.Add(ctx, inst, host)
	if err != nil {
		t.Fatal(err)
	}

	// Nothing published yet: stays pending, says why.
	got, err := r.svc.Verify(ctx, inst, host)
	if err != nil || got.State != domains.StatePending || !strings.HasPrefix(got.Failure, domains.FailTXTMissing+":") {
		t.Fatalf("empty DNS: %+v %v", got, err)
	}
	if got.CheckedAt.IsZero() {
		t.Fatal("checked_at not stamped")
	}

	// A CNAME without the TXT proves nothing.
	r.pointAtEdge(host)
	if got, _ = r.svc.Verify(ctx, inst, host); got.State != domains.StatePending {
		t.Fatalf("pointing without ownership: %+v", got)
	}

	// The TXT without the CNAME: verified.
	r.unpoint(host)
	r.publishTXT(d)
	if got, _ = r.svc.Verify(ctx, inst, host); got.State != domains.StateVerified || got.VerifiedAt.IsZero() ||
		!strings.HasPrefix(got.Failure, domains.FailNotPointing) {
		t.Fatalf("TXT only: %+v", got)
	}

	// The CNAME arrives: active.
	r.now = r.now.Add(time.Hour)
	r.pointAtEdge(host)
	if got, _ = r.svc.Verify(ctx, inst, host); got.State != domains.StateActive || got.Failure != "" {
		t.Fatalf("both: %+v", got)
	}
	// Becoming active does not make it the main address.
	if row := r.domain(host); row.ConfirmedAt.IsZero() || row.ActivatedAt.IsZero() || row.Canonical || row.Preferred {
		t.Fatalf("active row: %+v", row)
	}

	// The customer deletes the TXT after setup: still active.
	delete(r.dns.txt, domains.VerifyPrefix+host)
	r.now = r.now.Add(7 * time.Hour)
	if n, err := r.svc.Recheck(ctx, 10); err != nil || n != 1 {
		t.Fatalf("recheck: %d %v", n, err)
	}
	if r.domain(host).State != domains.StateActive {
		t.Fatal("a deleted TXT broke an active domain")
	}

	// The CNAME goes away: dangling, with a mark and a reason.
	r.unpoint(host)
	r.now = r.now.Add(7 * time.Hour)
	if _, err := r.svc.Recheck(ctx, 10); err != nil {
		t.Fatal(err)
	}
	row := r.domain(host)
	if row.State != domains.StateDangling || row.DanglingSince.IsZero() || row.Canonical ||
		!strings.HasPrefix(row.Failure, domains.FailNotPointing) {
		t.Fatalf("dangling row: %+v", row)
	}

	// Still wrong a day later: stays dangling, mark unchanged.
	since := row.DanglingSince
	r.now = r.now.Add(24 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if row = r.domain(host); row.State != domains.StateDangling || !row.DanglingSince.Equal(since) {
		t.Fatalf("dangling moved: %+v", row)
	}

	// Fixed: active again, the mark cleared.
	r.pointAtEdge(host)
	r.now = r.now.Add(time.Hour)
	if got, _ = r.svc.Verify(ctx, inst, host); got.State != domains.StateActive {
		t.Fatalf("fixed: %+v", got)
	}
	if row = r.domain(host); !row.DanglingSince.IsZero() || row.Canonical || row.Failure != "" {
		t.Fatalf("recovered row: %+v", row)
	}

	// Broken again and left: removed once the grace has passed.
	r.unpoint(host)
	r.now = r.now.Add(7 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.domain(host).State != domains.StateDangling {
		t.Fatal("not dangling again")
	}
	r.now = r.now.Add(71 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.domain(host).State != domains.StateDangling {
		t.Fatal("removed inside the grace")
	}
	r.now = r.now.Add(2 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if _, err := r.store.Domain(ctx, host); !errors.Is(err, domains.ErrNotFound) {
		t.Fatalf("still there after the grace: %v", err)
	}
	var failure string
	if err := r.store.Pool().QueryRow(ctx,
		`select failure from instance_domains where host = $1 and state = 'removed'`, host).Scan(&failure); err != nil ||
		!strings.HasPrefix(failure, domains.FailDanglingLong) {
		t.Fatalf("removal reason: %q %v", failure, err)
	}
}

func TestAnUnfinishedDomainExpiresAfterAWeek(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	d, _ := r.svc.Add(ctx, inst, "pending.customer.com")
	v, _ := r.svc.Add(ctx, inst, "verified.customer.com")
	r.publishTXT(v)
	if got, _ := r.svc.Verify(ctx, inst, v.Host); got.State != domains.StateVerified {
		t.Fatalf("setup: %+v", got)
	}

	r.now = r.now.Add(6 * 24 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.domain(d.Host).State != domains.StatePending || r.domain(v.Host).State != domains.StateVerified {
		t.Fatal("expired too early")
	}
	r.now = r.now.Add(2 * 24 * time.Hour)
	if n, err := r.svc.Recheck(ctx, 10); err != nil || n != 2 {
		t.Fatalf("recheck: %d %v", n, err)
	}
	for _, h := range []string{d.Host, v.Host} {
		if _, err := r.store.Domain(ctx, h); !errors.Is(err, domains.ErrNotFound) {
			t.Fatalf("%s is still live after a week: %v", h, err)
		}
	}
}

func TestDisagreeingResolversNeverMoveADomain(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	const host = "vpn.customer.com"
	d, _ := r.svc.Add(ctx, inst, host)

	other := newResolver("second")
	svc, err := domains.New(r.store, checkerOf(r.dns, other), r.reconf, func() time.Time { return r.now }, domainConfig(), quiet())
	if err != nil {
		t.Fatal(err)
	}
	// Only the first resolver has seen the records.
	r.publishTXT(d)
	r.pointAtEdge(host)
	got, err := svc.Verify(ctx, inst, host)
	if err != nil || got.State != domains.StatePending || !strings.HasPrefix(got.Failure, domains.FailDisagree) {
		t.Fatalf("a split vote activated a domain: %+v %v", got, err)
	}
	// The second catches up: now it goes through.
	other.txt = r.dns.txt
	other.cname = r.dns.cname
	if got, _ = svc.Verify(ctx, inst, host); got.State != domains.StateActive {
		t.Fatalf("agreement: %+v", got)
	}
	// A resolver that loses the record (stale cache) cannot dangle it.
	other.cname = map[string]string{}
	r.now = r.now.Add(7 * time.Hour)
	if got, _ = svc.Verify(ctx, inst, host); got.State != domains.StateActive || !strings.HasPrefix(got.Failure, domains.FailDisagree) {
		t.Fatalf("a split vote dangled an active domain: %+v", got)
	}
	// Every resolver down: no verdict either.
	r.dns.err, other.err = errors.New("timeout"), errors.New("timeout")
	if got, _ = svc.Verify(ctx, inst, host); got.State != domains.StateActive || !strings.HasPrefix(got.Failure, domains.FailDNSDown) {
		t.Fatalf("an outage dangled an active domain: %+v", got)
	}
}

// ── the canonical host and the agent ───────────────────────────────────────

func activate(t *testing.T, r *rig, inst, host string) {
	t.Helper()
	d, err := r.svc.Add(context.Background(), inst, host)
	if err != nil {
		t.Fatal(err)
	}
	r.publishTXT(d)
	r.pointAtEdge(host)
	r.now = r.now.Add(time.Minute)
	if got, err := r.svc.Verify(context.Background(), inst, host); err != nil || got.State != domains.StateActive {
		t.Fatalf("activating %s: %+v %v", host, got, err)
	}
}

// makeMain is the owner picking a main address.
func makeMain(t *testing.T, r *rig, inst, host string) {
	t.Helper()
	if _, err := r.svc.Main(context.Background(), inst, host); err != nil {
		t.Fatalf("main %s: %v", host, err)
	}
}

func TestTheCanonicalHostIsTheOwnersChoiceNeverTheNewestDomain(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	def := domains.DefaultHost(r.salt, "buy_1", botsDomain)

	// Activation changes nothing: no canonical change, no reconfigure.
	activate(t, r, inst, "one.customer.com")
	activate(t, r, inst, "two.customer.com")
	if r.canonical(inst) != def {
		t.Fatalf("a newly active domain became canonical: %s", r.canonical(inst))
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 0 || len(r.reconf.sent()) != 0 {
		t.Fatalf("activation restarted the bot: %d %+v", n, r.reconf.sent())
	}

	// The owner picks one: canonical, and exactly one reconfigure.
	got, err := r.svc.Main(ctx, inst, "two.customer.com")
	if err != nil || !got.Preferred || !got.Canonical {
		t.Fatalf("main two: %+v %v", got, err)
	}
	if r.canonical(inst) != "two.customer.com" || r.domain(def).Preferred || r.domain(def).Canonical {
		t.Fatalf("canonical after choosing two: %s", r.canonical(inst))
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("reconfigures after choosing two: %d", n)
	}
	// Picking what is already main changes and restarts nothing.
	makeMain(t, r, inst, "two.customer.com")
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 0 || len(r.reconf.sent()) != 1 {
		t.Fatalf("re-picking the main address restarted the bot: %+v", r.reconf.sent())
	}
	// Moving the choice to the other custom domain is one change.
	makeMain(t, r, inst, "one.customer.com")
	if r.canonical(inst) != "one.customer.com" || r.domain("two.customer.com").Preferred {
		t.Fatalf("canonical after choosing one: %s", r.canonical(inst))
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("reconfigures after moving: %d", n)
	}
	// Back to the default address.
	makeMain(t, r, inst, def)
	if r.canonical(inst) != def || !r.domain(def).Preferred || r.domain("one.customer.com").Preferred {
		t.Fatalf("canonical after choosing the default: %s", r.canonical(inst))
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("reconfigures after the default: %d", n)
	}

	// Removing the preferred domain clears the preference: the default is
	// preferred and canonical again, whoever was chosen.
	makeMain(t, r, inst, "one.customer.com")
	if _, err := r.svc.Remove(ctx, inst, "one.customer.com"); err != nil {
		t.Fatal(err)
	}
	if r.canonical(inst) != def || !r.domain(def).Preferred {
		t.Fatalf("canonical after removing the preferred: %s", r.canonical(inst))
	}
	// Removing a domain that was not the main one touches nothing.
	pre := len(r.reconf.sent())
	_, _ = r.svc.PushReconfigures(ctx, 10)
	if _, err := r.svc.Remove(ctx, inst, "two.customer.com"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 0 || len(r.reconf.sent()) != pre+1 {
		t.Fatalf("removing a side domain restarted the bot: %d", n)
	}
	// The view carries it.
	if o, _ := r.store.Owned(ctx, instance.ID(inst)); o.PublicHost != def {
		t.Fatalf("owned view: %q", o.PublicHost)
	}
}

func TestOnlyTheDefaultAndActiveHostsCanBeTheMainAddress(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	other := r.live("buy_2", "2")
	r.withCap(6)

	pend, _ := r.svc.Add(ctx, inst, "pending.customer.com")
	ver, _ := r.svc.Add(ctx, inst, "verified.customer.com")
	r.publishTXT(ver)
	_, _ = r.svc.Verify(ctx, inst, ver.Host)
	dang, _ := r.svc.Add(ctx, inst, "dangling.customer.com")
	r.publishTXT(dang)
	r.pointAtEdge(dang.Host)
	_, _ = r.svc.Verify(ctx, inst, dang.Host)
	r.unpoint(dang.Host)
	r.now = r.now.Add(7 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.domain(dang.Host).State != domains.StateDangling {
		t.Fatalf("setup: %+v", r.domain(dang.Host))
	}
	gone, _ := r.svc.Add(ctx, inst, "removed.customer.com")
	if _, err := r.svc.Remove(ctx, inst, gone.Host); err != nil {
		t.Fatal(err)
	}
	activate(t, r, other, "theirs.customer.com")

	for _, h := range []string{pend.Host, ver.Host, dang.Host} {
		if _, err := r.svc.Main(ctx, inst, h); refusalReason(err) != domains.ReasonNotActive {
			t.Errorf("main %s: %v", h, err)
		}
	}
	for _, h := range []string{gone.Host, "theirs.customer.com", "nobody.customer.com"} {
		if _, err := r.svc.Main(ctx, inst, h); refusalReason(err) != domains.ReasonUnknownHost {
			t.Errorf("main %s: %v", h, err)
		}
	}
	def := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	if r.canonical(inst) != def || r.domain(def).Preferred != true {
		t.Fatalf("a refused pick moved something: %s", r.canonical(inst))
	}
}

func TestAPreferredDomainThatDanglesFallsBackAndComesBackByItself(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	def := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	activate(t, r, inst, "vpn.customer.com")
	makeMain(t, r, inst, "vpn.customer.com")
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("choice: %d", n)
	}

	// DNS breaks: canonical falls back to the default, once; the preference stays.
	r.unpoint("vpn.customer.com")
	r.now = r.now.Add(7 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.canonical(inst) != def || !r.domain("vpn.customer.com").Preferred {
		t.Fatalf("while dangling: canonical %s, row %+v", r.canonical(inst), r.domain("vpn.customer.com"))
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("fallback: %d", n)
	}
	// Another recheck while still broken is not another change.
	r.now = r.now.Add(11 * time.Minute)
	_, _ = r.svc.Recheck(ctx, 10)
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 0 {
		t.Fatalf("still dangling: %d", n)
	}

	// DNS fixed: back to the preferred one, once.
	r.pointAtEdge("vpn.customer.com")
	r.now = r.now.Add(11 * time.Minute)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.canonical(inst) != "vpn.customer.com" {
		t.Fatalf("after recovery: %s", r.canonical(inst))
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("recovery: %d", n)
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 0 {
		t.Fatalf("extra: %d", n)
	}
}

func TestAgentIsToldOncePerCanonicalChangeAndRetriedUntilItAccepts(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	def := domains.DefaultHost(r.salt, "buy_1", botsDomain)

	// Nothing to say yet: the agent was provisioned with the default.
	if n, err := r.svc.PushReconfigures(ctx, 10); err != nil || n != 0 || len(r.reconf.sent()) != 0 {
		t.Fatalf("pushed with nothing to say: %d %v %v", n, err, r.reconf.sent())
	}

	// A domain goes active: the agent is unreachable at first.
	r.reconf.fail = 2
	activate(t, r, inst, "vpn.customer.com")
	makeMain(t, r, inst, "vpn.customer.com")
	for i := 0; i < 2; i++ {
		if n, _ := r.svc.PushReconfigures(ctx, 10); n != 0 {
			t.Fatalf("pass %d claimed success", i)
		}
	}
	if len(r.reconf.sent()) != 0 {
		t.Fatal("a failed call was recorded as sent")
	}
	// It comes back: one command, with the new URL and a key for this change.
	if n, err := r.svc.PushReconfigures(ctx, 10); err != nil || n != 1 {
		t.Fatalf("third pass: %d %v", n, err)
	}
	sent := r.reconf.sent()
	if len(sent) != 1 || sent[0].url != "https://vpn.customer.com" || sent[0].server != "srv_1" ||
		sent[0].instance != inst || sent[0].key != "domain:"+inst+":vpn.customer.com:1" {
		t.Fatalf("sent: %+v", sent)
	}
	// Acknowledged: no more.
	for i := 0; i < 3; i++ {
		_, _ = r.svc.PushReconfigures(ctx, 10)
	}
	if len(r.reconf.sent()) != 1 {
		t.Fatalf("sent again after the agent accepted: %+v", r.reconf.sent())
	}

	// DNS breaks: the canonical host goes straight back to the default (the
	// custom host no longer works for visitors), and the agent is told.
	r.unpoint("vpn.customer.com")
	r.now = r.now.Add(7 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.canonical(inst) != def {
		t.Fatalf("canonical while dangling: %s", r.canonical(inst))
	}
	_, _ = r.svc.PushReconfigures(ctx, 10)
	sent = r.reconf.sent()
	if len(sent) != 2 || sent[1].url != "https://"+def || sent[1].key != "domain:"+inst+":"+def+":2" {
		t.Fatalf("after dangling: %+v", sent)
	}

	// Fixed again: back to the custom host, a third distinct key.
	r.pointAtEdge("vpn.customer.com")
	r.now = r.now.Add(11 * time.Minute)
	_, _ = r.svc.Recheck(ctx, 10)
	_, _ = r.svc.PushReconfigures(ctx, 10)
	sent = r.reconf.sent()
	if len(sent) != 3 || sent[2].url != "https://vpn.customer.com" || sent[2].key != "domain:"+inst+":vpn.customer.com:3" {
		t.Fatalf("after recovery: %+v", sent)
	}

	// Removal of the canonical custom domain: default again.
	if _, err := r.svc.Remove(ctx, inst, "vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	_, _ = r.svc.PushReconfigures(ctx, 10)
	sent = r.reconf.sent()
	if len(sent) != 4 || sent[3].url != "https://"+def || sent[3].key != "domain:"+inst+":"+def+":4" {
		t.Fatalf("after removal: %+v", sent)
	}
}

func TestAChangeThatIsReversedBeforeTheAgentHearsIsStillSent(t *testing.T) {
	// The marker is a sequence, not a flag: two changes in a row are two keys,
	// and the agent ends on the newer one.
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	def := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	activate(t, r, inst, "vpn.customer.com")
	makeMain(t, r, inst, "vpn.customer.com")
	if _, err := r.svc.Remove(ctx, inst, "vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("pass: %d", n)
	}
	sent := r.reconf.sent()
	if len(sent) != 1 || sent[0].url != "https://"+def || !strings.HasSuffix(sent[0].key, ":2") {
		t.Fatalf("sent: %+v", sent)
	}
}

func TestNoReconfigureForAnInstanceWithoutAPublicSurfaceOrOneThatIsGone(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	r.prov.noUpstream = true
	quiet := r.buy("buy_1", "1") // never reported an upstream
	activate(t, r, quiet, "quiet.customer.com")
	makeMain(t, r, quiet, "quiet.customer.com")
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 0 || len(r.reconf.sent()) != 0 {
		t.Fatalf("reconfigured an instance with no public surface: %+v", r.reconf.sent())
	}
	// Once the agent reports an upstream the pending change is delivered.
	if err := r.store.SetPublicUpstream(ctx, instance.ID(quiet), "http://inst-quiet:8082"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("the pending change was lost: %d", n)
	}

	gone := r.live("buy_2", "2")
	activate(t, r, gone, "gone.customer.com")
	if _, err := r.store.Want(ctx, instance.ID(gone), instance.DesiredRemoved, r.now); err != nil {
		t.Fatal(err)
	}
	before := len(r.reconf.sent())
	_, _ = r.svc.PushReconfigures(ctx, 10)
	if len(r.reconf.sent()) != before {
		t.Fatal("reconfigured a removed instance")
	}
}

func TestTheHostsOfARemovedInstanceAreFreed(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	a := r.live("buy_1", "1")
	b := r.live("buy_2", "2")
	activate(t, r, a, "vpn.customer.com")
	if _, err := r.store.Want(ctx, instance.ID(a), instance.DesiredRemoved, r.now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Add(ctx, b, "vpn.customer.com"); refusalReason(err) != domains.ReasonTaken {
		t.Fatalf("before the sweep: %v", err)
	}
	if _, err := r.svc.Recheck(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Add(ctx, b, "vpn.customer.com"); err != nil {
		t.Fatalf("the name stayed locked to a dead instance: %v", err)
	}
}

// ── the edge ───────────────────────────────────────────────────────────────

func TestTheEdgeMayGetCertificatesOnlyForHostsThatAreServed(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	def := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	r.withCap(6)

	pend, _ := r.svc.Add(ctx, inst, "pending.customer.com")
	ver, _ := r.svc.Add(ctx, inst, "verified.customer.com")
	r.publishTXT(ver)
	_, _ = r.svc.Verify(ctx, inst, ver.Host)
	activate(t, r, inst, "active.customer.com")
	makeMain(t, r, inst, "active.customer.com")
	dang, _ := r.svc.Add(ctx, inst, "dangling.customer.com")
	r.publishTXT(dang)
	r.pointAtEdge(dang.Host)
	_, _ = r.svc.Verify(ctx, inst, dang.Host)
	r.unpoint(dang.Host)
	r.now = r.now.Add(7 * time.Hour)
	_, _ = r.svc.Recheck(ctx, 10)
	if r.domain(dang.Host).State != domains.StateDangling {
		t.Fatalf("setup: %+v", r.domain(dang.Host))
	}
	removed, _ := r.svc.Add(ctx, inst, "removed.customer.com")
	if _, err := r.svc.Remove(ctx, inst, removed.Host); err != nil {
		t.Fatal(err)
	}

	type want struct{ allow, found bool }
	table := map[string]want{
		def:                     {true, true},
		strings.ToUpper(def):    {true, true}, // case and a trailing dot do not matter
		def + ".":               {true, true},
		pend.Host:               {false, false},
		ver.Host:                {false, false},
		"active.customer.com":   {true, true},
		dang.Host:               {false, true}, // no new certificates, but old links still work
		"stranger.customer.com": {false, false},
		"unknown." + botsDomain: {false, false}, // a made-up name under the wildcard
		"":                      {false, false},
		"bad host":              {false, false},
	}
	for host, w := range table {
		if got := r.svc.Allow(ctx, host); got != w.allow {
			t.Errorf("allow %q: got %v, want %v", host, got, w.allow)
		}
		rt, err := r.svc.Route(ctx, host)
		if err != nil || rt.Found != w.found {
			t.Errorf("route %q: found=%v err=%v, want found=%v", host, rt.Found, err, w.found)
		}
	}
	// The canonical host is the active custom one: not the default, and not
	// the dangling host the visitor happens to have arrived on.
	rt, _ := r.svc.Route(ctx, dang.Host)
	if rt.Instance != inst || rt.Server != "srv_1" || rt.Upstream != "http://inst-buy_1:8082" ||
		rt.Canonical != "https://active.customer.com" {
		t.Fatalf("route of a dangling host: %+v", rt)
	}
	if rt, _ = r.svc.Route(ctx, def); rt.Canonical != "https://active.customer.com" {
		t.Fatalf("route of the default: %+v", rt)
	}
}

func TestRemovedAndLapsedAndHostlessInstancesAreNotServed(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	def := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	activate(t, r, inst, "vpn.customer.com")

	if _, err := r.svc.Remove(ctx, inst, "vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	if r.svc.Allow(ctx, "vpn.customer.com") {
		t.Fatal("a removed host is allowed")
	}
	if rt, _ := r.svc.Route(ctx, "vpn.customer.com"); rt.Found {
		t.Fatal("a removed host routes")
	}

	// A subscription past its grace is not served even before the reconciler
	// has removed the instance (the free plan has no grace: term only).
	r.now = start.Add(31 * 24 * time.Hour)
	if r.svc.Allow(ctx, def) {
		t.Fatal("a lapsed instance may get a certificate")
	}
	if rt, _ := r.svc.Route(ctx, def); rt.Found {
		t.Fatal("a lapsed instance routes")
	}
	r.now = start

	if _, err := r.store.Want(ctx, instance.ID(inst), instance.DesiredRemoved, r.now); err != nil {
		t.Fatal(err)
	}
	if r.svc.Allow(ctx, def) {
		t.Fatal("a removed instance may get a certificate")
	}
	if rt, _ := r.svc.Route(ctx, def); rt.Found {
		t.Fatal("a removed instance routes")
	}

	// An instance whose agent has not reported an upstream cannot be proxied
	// to: allowed (the name is legitimate), but not routable.
	r.prov.noUpstream = true
	quiet := r.buy("buy_2", "2")
	qdef := domains.DefaultHost(r.salt, "buy_2", botsDomain)
	_ = quiet
	if !r.svc.Allow(ctx, qdef) {
		t.Fatal("a live instance's default host is refused a certificate")
	}
	if rt, _ := r.svc.Route(ctx, qdef); rt.Found {
		t.Fatal("routed to an instance with no upstream")
	}
}

func TestAStaleConfirmationIsCheckedAgainBeforeACertificateIsAllowed(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	activate(t, r, inst, "vpn.customer.com")

	// Within the recheck interval the last confirmation is trusted: even a
	// DNS outage does not matter.
	r.now = r.now.Add(5 * time.Hour)
	r.dns.err = errors.New("down")
	if !r.svc.Allow(ctx, "vpn.customer.com") {
		t.Fatal("a fresh confirmation was not trusted")
	}
	r.dns.err = nil

	// Older than the interval: DNS is asked synchronously. Still right -> true.
	r.now = r.now.Add(2 * time.Hour)
	if !r.svc.Allow(ctx, "vpn.customer.com") {
		t.Fatal("a stale but still correct domain was refused")
	}
	if r.domain("vpn.customer.com").ConfirmedAt.Before(r.now) {
		t.Fatal("the synchronous check did not refresh the confirmation")
	}

	// Stale and DNS has moved away: refused, and the domain dangles on the spot.
	r.now = r.now.Add(7 * time.Hour)
	r.unpoint("vpn.customer.com")
	if r.svc.Allow(ctx, "vpn.customer.com") {
		t.Fatal("a certificate was allowed for a host whose DNS no longer points here")
	}
	if r.domain("vpn.customer.com").State != domains.StateDangling {
		t.Fatalf("not dangling: %+v", r.domain("vpn.customer.com"))
	}
	if r.canonical(inst) != domains.DefaultHost(r.salt, "buy_1", botsDomain) {
		t.Fatal("canonical did not return to the default")
	}

	// Stale and DNS unreachable: no certificate on a guess.
	activateAgain := r.domain("vpn.customer.com")
	_ = activateAgain
	r.pointAtEdge("vpn.customer.com")
	r.now = r.now.Add(11 * time.Minute)
	_, _ = r.svc.Verify(ctx, inst, "vpn.customer.com")
	r.now = r.now.Add(7 * time.Hour)
	r.dns.err = errors.New("down")
	if r.svc.Allow(ctx, "vpn.customer.com") {
		t.Fatal("allowed on a stale confirmation with DNS unreachable")
	}
}

// ── the plan's domain limit ────────────────────────────────────────────────

func (r *rig) setPlanLimit(n *int) {
	r.t.Helper()
	ctx := context.Background()
	p, err := r.store.Plan(ctx, "plan_free")
	if err != nil {
		r.t.Fatal(err)
	}
	p.MaxDomains = n
	if err := r.store.SavePlan(ctx, p); err != nil {
		r.t.Fatal(err)
	}
}

func TestTheInstancesPlanDecidesTheDomainLimit(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	r.withCap(2) // the platform default
	inst := r.live("buy_1", "1")

	// NULL on the plan: the platform default.
	if l, u, err := r.svc.Quota(ctx, inst); err != nil || l != 2 || u != 0 {
		t.Fatalf("quota: %d/%d %v", u, l, err)
	}
	for _, h := range []string{"a.customer.com", "b.customer.com"} {
		if _, err := r.svc.Add(ctx, inst, h); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.svc.Add(ctx, inst, "c.customer.com"); refusalReason(err) != domains.ReasonLimit {
		t.Fatalf("over the default: %v", err)
	}

	// An explicit 1 is lower than what is there: nothing is removed, nothing new fits.
	one := 1
	r.setPlanLimit(&one)
	if l, u, _ := r.svc.Quota(ctx, inst); l != 1 || u != 2 {
		t.Fatalf("quota after lowering: %d/%d", u, l)
	}
	if got, _ := r.svc.List(ctx, inst); len(got) != 3 {
		t.Fatalf("lowering the limit removed domains: %d", len(got))
	}
	if _, err := r.svc.Add(ctx, inst, "c.customer.com"); refusalReason(err) != domains.ReasonLimit {
		t.Fatalf("over the plan limit: %v", err)
	}
	// Removing brings it under; one more then fits, a second does not.
	if _, err := r.svc.Remove(ctx, inst, "a.customer.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Add(ctx, inst, "c.customer.com"); refusalReason(err) != domains.ReasonLimit {
		t.Fatalf("still at the limit: %v", err)
	}
	if _, err := r.svc.Remove(ctx, inst, "b.customer.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Add(ctx, inst, "c.customer.com"); err != nil {
		t.Fatalf("under the limit: %v", err)
	}
	if _, err := r.svc.Add(ctx, inst, "d.customer.com"); refusalReason(err) != domains.ReasonLimit {
		t.Fatalf("second on a limit of 1: %v", err)
	}

	// 0: not part of this plan, a different reason.
	zero := 0
	r.setPlanLimit(&zero)
	if _, err := r.svc.Add(ctx, inst, "e.customer.com"); refusalReason(err) != domains.ReasonPlanNoDomains {
		t.Fatalf("a plan with no domains: %v", err)
	}
	// Back to NULL: the default.
	r.setPlanLimit(nil)
	if _, err := r.svc.Add(ctx, inst, "e.customer.com"); err != nil {
		t.Fatalf("default again: %v", err)
	}
	if r.svc.PlanLimit(nil) != 2 || r.svc.PlanLimit(&zero) != 0 || r.svc.PlanLimit(&one) != 1 {
		t.Fatal("PlanLimit")
	}
}

// ── instances made before the feature was on ───────────────────────────────

func TestInstancesMadeBeforeDomainsWereOnGetTheirAddressOneAtATime(t *testing.T) {
	r := setup(t, "")
	ctx := context.Background()
	first, second := r.live("buy_1", "1"), r.live("buy_2", "2")

	on := domainConfig()
	on.Salt = r.salt
	svc, err := domains.New(r.store, checkerOf(r.dns), r.reconf, func() time.Time { return r.now }, on, quiet())
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc

	if n, err := r.svc.Backfill(ctx); err != nil || n != 1 {
		t.Fatalf("first pass: %d %v", n, err)
	}
	if n, _ := r.svc.PushReconfigures(ctx, 10); n != 1 {
		t.Fatalf("one bot restarts per pass, got %d", n)
	}
	// The same host the saga would have minted.
	want := domains.DefaultHost(r.salt, "buy_1", botsDomain)
	if got := r.canonical(first); got != want {
		t.Fatalf("canonical %q, want %q", got, want)
	}
	if got := r.reconf.sent()[0].url; got != "https://"+want {
		t.Fatalf("told %q", got)
	}
	if !r.svc.Allow(ctx, want) {
		t.Fatal("the edge may not get a certificate for it")
	}
	if rt, err := r.svc.Route(ctx, want); err != nil || !rt.Found {
		t.Fatalf("route %+v %v", rt, err)
	}

	if n, err := r.svc.Backfill(ctx); err != nil || n != 1 {
		t.Fatalf("second pass: %d %v", n, err)
	}
	r.canonical(second)
	for i := 0; i < 2; i++ {
		if n, err := r.svc.Backfill(ctx); err != nil || n != 0 {
			t.Fatalf("backfill is not idempotent: %d %v", n, err)
		}
	}
}

func TestABackfilledAddressNeverTakesOverTheOwnersOwnDomain(t *testing.T) {
	r := setup(t, "")
	ctx := context.Background()
	inst := r.live("buy_1", "1")

	on := domainConfig()
	on.Salt = r.salt
	svc, err := domains.New(r.store, checkerOf(r.dns), r.reconf, func() time.Time { return r.now }, on, quiet())
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc
	// The owner adds and chooses a domain before the backfill reaches the bot.
	activate(t, r, inst, "vpn.customer.com")
	makeMain(t, r, inst, "vpn.customer.com")

	if _, err := r.svc.Backfill(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.canonical(inst); got != "vpn.customer.com" {
		t.Fatalf("canonical %q", got)
	}
	if list, _ := r.store.Domains(ctx, inst); len(list) != 2 {
		t.Fatalf("hosts %+v", list)
	}
}

func TestAProductWithoutAWebPageGetsNoAddressAndIsNeverServed(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	inst := r.live("buy_1", "1")
	host := r.canonical(inst)
	if !r.svc.Allow(ctx, host) {
		t.Fatal("a product with a page must be certified")
	}

	// The same bot on a platform where its product has no subscription page.
	off := domainConfig()
	off.Products = nil
	svc, err := domains.New(r.store, checkerOf(r.dns), r.reconf, func() time.Time { return r.now }, off, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if svc.Allow(ctx, host) {
		t.Error("certified a product without a page")
	}
	if route, err := svc.Route(ctx, host); err != nil || route.Found {
		t.Errorf("routed a product without a page: %+v %v", route, err)
	}
	_, err = svc.Add(ctx, inst, "shop.customer.com")
	var refusal *domains.Refusal
	if !errors.As(err, &refusal) || refusal.Reason != domains.ReasonNoWebPage {
		t.Errorf("add: %v", err)
	}
}

// The operator can change the bots' domain without a restart: existing bots
// move to it one per pass, and each is told its new address.
func TestAChangedBotsDomainMovesExistingBotsOneAtATime(t *testing.T) {
	r := setup(t, botsDomain)
	ctx := context.Background()
	first, second := r.live("buy_1", "1"), r.live("buy_2", "2")
	for _, i := range []string{first, second} {
		r.canonical(i)
	}
	_, _ = r.svc.PushReconfigures(ctx, 10)

	base := botsDomain
	cfg := domainConfig()
	cfg.Salt = r.salt
	cfg.Live = func() domains.Zone { return domains.Zone{BotsDomain: base} }
	svc, err := domains.New(r.store, checkerOf(r.dns), r.reconf, func() time.Time { return r.now }, cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc
	if n, err := svc.Backfill(ctx); err != nil || n != 0 {
		t.Fatalf("nothing to move yet: %d %v", n, err)
	}
	base = "newbots.net"
	for pass, inst := range []string{first, second} {
		if n, err := svc.Backfill(ctx); err != nil || n != 1 {
			t.Fatalf("pass %d: %d %v", pass, n, err)
		}
		want := r.canonical(inst)
		if !strings.HasSuffix(want, ".newbots.net") {
			t.Fatalf("address %q", want)
		}
		if n, _ := svc.PushReconfigures(ctx, 10); n != 1 {
			t.Fatalf("one bot restarts per pass, got %d", n)
		}
	}
	if svc.EdgeTarget() != "edge.newbots.net" {
		t.Fatalf("target %q", svc.EdgeTarget())
	}
	base = ""
	if svc.Enabled() {
		t.Fatal("switched off, still on")
	}
}
