package saga_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/payclient"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/saga"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// The runner is tested against the real store, on a real Postgres, because
// half of what keeps a purchase safe is in the schema: the guarded state update
// that stops two runners settling one purchase, and the transaction that makes
// a completion land whole. A fake store would pass every test here and prove
// none of them.
//
//	CREATOR_TEST_DSN='postgres://.../creator_test' go test ./internal/saga/

var start = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func ton(minor int64) moneyv1.Positive { return moneyv1.MustPositive(moneyv1.AssetTON, minor) }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// ── a wallet that behaves like the real one ────────────────────────────────

// fakeWallet replays on a repeated idempotency key, exactly as the ledger does.
// That is what makes "charged twice" detectable here: captured and released
// count how many times something actually happened, not how many calls were
// made. A fake that simply recorded calls would report a replay as a second
// charge and a genuine double charge as one.
type fakeWallet struct {
	mu sync.Mutex

	seen    map[string]bool             // idempotency keys already honoured
	held    map[string]moneyv1.Positive // holdID -> amount
	settled map[string]string           // holdID -> "captured" | "released"

	holds    int // effects, not calls
	captured int
	released int

	balance   *moneyv1.Positive // nil means "can afford anything"
	failWith  error             // fails every call
	failHold  map[string]error  // fails calls about one reservation
	callCount int

	failRelease error // fails releases only
}

func newWallet() *fakeWallet {
	return &fakeWallet{
		seen:     map[string]bool{},
		held:     map[string]moneyv1.Positive{},
		settled:  map[string]string{},
		failHold: map[string]error{},
	}
}

// trouble reports the error this wallet should return for a call, if any. It is
// not locked: every caller already holds the mutex.
func (w *fakeWallet) trouble(holdID string) error {
	if w.failWith != nil {
		return w.failWith
	}
	return w.failHold[holdID]
}

func (w *fakeWallet) PlaceHold(_ context.Context, key, holdID, _ string, p moneyv1.Positive) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.callCount++
	if err := w.trouble(holdID); err != nil {
		return err
	}
	if w.seen[key] {
		return nil // replay
	}
	if w.balance != nil && w.balance.Minor() < p.Minor() {
		return fmt.Errorf("%w: balance %d is below %d",
			purchase.ErrInsufficientFunds, w.balance.Minor(), p.Minor())
	}
	w.seen[key] = true
	w.held[holdID] = p
	w.holds++
	return nil
}

func (w *fakeWallet) Capture(_ context.Context, key, holdID, _ string, _ moneyv1.Positive) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.callCount++
	if err := w.trouble(holdID); err != nil {
		return err
	}
	if w.seen[key] {
		return nil
	}
	if state, ok := w.settled[holdID]; ok {
		// The real wallet (store.CaptureHold) answers a capture of an
		// already-captured hold for the same amount with success, whatever the
		// key; only a released hold is refused as settled.
		if state == "captured" {
			return nil
		}
		return fmt.Errorf("%w: it was %s", payclient.ErrHoldSettled, state)
	}
	if _, ok := w.held[holdID]; !ok {
		return fmt.Errorf("%w: %s", payclient.ErrHoldNotFound, holdID)
	}
	w.seen[key] = true
	w.settled[holdID] = "captured"
	w.captured++
	return nil
}

func (w *fakeWallet) Release(_ context.Context, key, holdID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.callCount++
	if err := w.trouble(holdID); err != nil {
		return err
	}
	if w.seen[key] {
		return nil
	}
	if w.failRelease != nil {
		return w.failRelease
	}
	if state, ok := w.settled[holdID]; ok {
		// Like store.releaseHoldWithin: releasing a released hold replays.
		if state == "released" {
			return nil
		}
		return fmt.Errorf("%w: it was %s", payclient.ErrHoldSettled, state)
	}
	if _, ok := w.held[holdID]; !ok {
		return fmt.Errorf("%w: %s", payclient.ErrHoldNotFound, holdID)
	}
	w.seen[key] = true
	w.settled[holdID] = "released"
	w.released++
	return nil
}

// ── a provisioner ──────────────────────────────────────────────────────────

// echoImages is what a test server holds: both builds the tests sell.
var echoImages = []string{"registry/echo@sha256:abc", "registry/echo@sha256:def"}

type provisionCall struct {
	key string
	req purchase.ProvisionRequest
}

type fakeProvisioner struct {
	mu sync.Mutex

	calls     []provisionCall
	teardowns []string
	created   map[string]instance.Observed
	reason    string
	failWith  error

	// observedAt is the agent's clock in a status reply. Zero models a
	// provisioner that gave no time.
	observedAt time.Time
}

func newProvisioner() *fakeProvisioner {
	return &fakeProvisioner{created: map[string]instance.Observed{}}
}

func (p *fakeProvisioner) Provision(_ context.Context, key string, req purchase.ProvisionRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failWith != nil {
		return p.failWith
	}
	p.calls = append(p.calls, provisionCall{key: key, req: req})
	if _, ok := p.created[req.InstanceID]; !ok {
		p.created[req.InstanceID] = instance.ObservedProvisioning
	}
	return nil
}

func (p *fakeProvisioner) Teardown(_ context.Context, _, _, instanceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.teardowns = append(p.teardowns, instanceID)
	delete(p.created, instanceID)
	return nil
}

func (p *fakeProvisioner) Status(_ context.Context, _, instanceID string) (purchase.Status, error) {
	o, reason, err := p.status(instanceID)
	return purchase.Status{Observed: o, Reason: reason, AdminURL: "http://10.0.0.1:8081", ObservedAt: p.seenAt()}, err
}

func (p *fakeProvisioner) seenAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.observedAt
}

func (p *fakeProvisioner) status(instanceID string) (instance.Observed, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	o, ok := p.created[instanceID]
	if !ok {
		return instance.ObservedUnknown, "", nil
	}
	return o, p.reason, nil
}

func (p *fakeProvisioner) becomes(o instance.Observed, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reason = reason
	for id := range p.created {
		p.created[id] = o
	}
}

func (p *fakeProvisioner) sent() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

// ── the rig ────────────────────────────────────────────────────────────────

type rig struct {
	store  *store.Store
	wallet *fakeWallet
	prov   *fakeProvisioner
	runner *saga.Runner
	offer  catalog.Offer
	now    time.Time
}

func setup(t *testing.T, cfg saga.Config) *rig {
	t.Helper()
	dsn := os.Getenv("CREATOR_TEST_DSN")
	if dsn == "" {
		t.Skip("CREATOR_TEST_DSN is not set")
	}
	exclusive(t, dsn)

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := pool.Exec(context.Background(),
		`truncate instances, subscriptions, purchases, plans, product_versions, products, servers, topups cascade`); err != nil {
		t.Fatalf("reset: %v", err)
	}
	t.Cleanup(pool.Close)

	s := store.FromPool(pool)
	ctx := context.Background()

	if err := s.SaveProduct(ctx, catalog.Product{
		ID: "prod_1", Slug: "echo", Title: "Echo Bot", CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveVersion(ctx, catalog.ProductVersion{
		ID: "ver_1", Product: "prod_1", Version: "1.0.0",
		ArtifactRef: "registry/echo@sha256:abc", Released: true, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePlan(ctx, catalog.Plan{
		ID: "plan_1", Product: "prod_1", Version: "ver_1", Title: "Pro monthly",
		Price: ton(2_500_000_000), Term: catalog.Term{Days: 30},
		Renewable: true, GracePeriodDays: 3, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}

	r := &rig{store: s, wallet: newWallet(), prov: newProvisioner(), now: start}
	if err := s.SaveServer(ctx, placement.Server{
		ID: "srv_1", Capacity: 10, MemoryFreeMB: 4096, LastSeen: r.now, Images: echoImages}); err != nil {
		t.Fatal(err)
	}

	if cfg.Revenue == "" {
		cfg.Revenue = "system:creator-revenue"
	}
	runner, err := saga.New(s, r.wallet, r.prov, func() time.Time { return r.now }, cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	r.runner = runner

	offer, err := s.Offer(ctx, "plan_1")
	if err != nil {
		t.Fatal(err)
	}
	r.offer = offer
	return r
}

// exclusive takes a database-wide advisory lock for the duration of one test.
//
// Every test here starts by truncating the whole schema, and the store tests
// use the same database. `go test ./...` runs packages in parallel by default,
// so without this, running the suite the obvious way fails in ways that look
// like real bugs and are not.
//
// The lock is held on its own connection — a pool hands out a different
// connection each call, and a session-level lock taken on one of those would be
// released the moment that connection went back — and dropped when it closes.
//
// This is a copy of the one in the store tests, because an external test
// package cannot be imported from another one. Both must name the same lock.
func exclusive(t *testing.T, dsn string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect for lock: %v", err)
	}
	if _, err := conn.Exec(ctx, `select pg_advisory_lock(hashtext('creator-tests'))`); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
}

func (r *rig) begin(t *testing.T, id purchase.ID, user subscription.UserID) purchase.Purchase {
	t.Helper()
	p, err := purchase.New(id, user, r.offer, r.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.Begin(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

// age backdates every unfinished purchase, so the database — which is what
// decides staleness — sees them as having waited.
//
// It has to turn the touch trigger off to do it, because updated_at cannot be
// forged by an ordinary update. That is the property being worked around here,
// and it is the same property that makes "stuck for two hours" mean something
// in production.
func (r *rig) age(t *testing.T, d time.Duration) {
	t.Helper()
	ctx := context.Background()
	if _, err := r.store.Pool().Exec(ctx,
		`alter table purchases disable trigger purchases_touch_updated_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Pool().Exec(ctx,
		`update purchases set updated_at = now() - $1::interval
		  where state in ('requested', 'held', 'provisioning')`, d.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Pool().Exec(ctx,
		`alter table purchases enable trigger purchases_touch_updated_at`); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) reload(t *testing.T, id purchase.ID) purchase.Purchase {
	t.Helper()
	p, err := r.store.Purchase(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// sweep runs one pass and fails the test only on a store-level error. A step
// that could not advance is the runner's own business, and the sweep logging
// and carrying on is the behaviour under test.
func (r *rig) sweep(t *testing.T) {
	t.Helper()
	if _, err := r.runner.Sweep(context.Background(), 50); err != nil {
		t.Fatalf("sweep: %v", err)
	}
}

// ── the happy path ─────────────────────────────────────────────────────────

func TestAPurchaseRunsToCompletion(t *testing.T) {
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")

	r.sweep(t) // requested -> held
	if got := r.reload(t, p.ID).State; got != purchase.StateHeld {
		t.Fatalf("after the first pass the purchase is %s", got)
	}

	r.sweep(t) // held -> provisioning, request sent
	after := r.reload(t, p.ID)
	if after.State != purchase.StateProvisioning {
		t.Fatalf("after the second pass the purchase is %s", after.State)
	}
	if after.Server != "srv_1" || after.Instance != p.InstanceID() {
		t.Fatalf("placement was not pinned: %+v", after)
	}
	if r.prov.sent() != 1 {
		t.Fatalf("the provisioner saw %d requests", r.prov.sent())
	}
	if r.prov.calls[0].req.ArtifactRef != "registry/echo@sha256:abc" {
		t.Errorf("the request carried %q", r.prov.calls[0].req.ArtifactRef)
	}

	r.sweep(t) // still coming up: nothing should change
	if got := r.reload(t, p.ID).State; got != purchase.StateProvisioning {
		t.Fatalf("a purchase still coming up moved to %s", got)
	}
	if r.wallet.captured != 0 {
		t.Fatal("nothing may be captured before the instance is up")
	}

	r.prov.becomes(instance.ObservedRunning, "")
	r.sweep(t) // provisioning -> completed

	done := r.reload(t, p.ID)
	if done.State != purchase.StateCompleted {
		t.Fatalf("the purchase is %s", done.State)
	}
	if r.wallet.captured != 1 {
		t.Fatalf("captured %d times", r.wallet.captured)
	}

	sub, err := r.store.Subscription(context.Background(), done.Subscription)
	if err != nil {
		t.Fatalf("the subscription must exist: %v", err)
	}
	if sub.ExpiresAt.Sub(sub.StartedAt) != 30*24*time.Hour {
		t.Errorf("term is %v", sub.ExpiresAt.Sub(sub.StartedAt))
	}
	inst, found, err := r.store.InstanceFor(context.Background(), sub.ID)
	if err != nil || !found {
		t.Fatalf("the instance must exist: %v %v", found, err)
	}
	if inst.Observed != instance.ObservedRunning || inst.Server != "srv_1" {
		t.Errorf("instance came out as %+v", inst)
	}

	// And a further sweep is a no-op: a finished purchase is finished.
	r.sweep(t)
	if r.wallet.captured != 1 {
		t.Fatalf("a later sweep captured again: %d", r.wallet.captured)
	}
}

// ── a buyer who cannot pay ─────────────────────────────────────────────────

func TestABuyerWhoCannotPayIsRefusedNotFailed(t *testing.T) {
	// Refused and failed are different things. Refused means the wallet would
	// not hold the price and nothing moved; failed means something went wrong
	// after money was reserved. A buyer should be told the first plainly.
	r := setup(t, saga.Config{})
	broke := ton(1_000_000_000)
	r.wallet.balance = &broke

	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)

	after := r.reload(t, p.ID)
	if after.State != purchase.StateRefused {
		t.Fatalf("the purchase is %s", after.State)
	}
	if after.Failure == "" {
		t.Error("a refused purchase must say why")
	}
	if r.wallet.holds != 0 || r.wallet.captured != 0 {
		t.Fatal("nothing may have been reserved or charged")
	}

	// The plan is free again: a refusal must not lock the buyer out of
	// retrying once they top up.
	retry, err := purchase.New("buy_2", "user_1", r.offer, r.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.Begin(context.Background(), retry); err != nil {
		t.Fatalf("a retry after a refusal must be allowed: %v", err)
	}
}

// ── the crash that would charge twice ──────────────────────────────────────

func TestACrashBetweenCaptureAndTheWriteChargesOnce(t *testing.T) {
	// This is the failure the derived keys exist for. The capture lands, the
	// process dies before the completion is written, and the resumed runner
	// captures again. The wallet must replay rather than take the money twice.
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")

	// Capture with the key the runner itself will use — exactly the state a
	// crash between the capture and the write would leave behind.
	if err := r.wallet.Capture(context.Background(),
		p.CaptureKey(), p.HoldID(), "system:creator-revenue", p.Price); err != nil {
		t.Fatal(err)
	}
	if r.wallet.captured != 1 {
		t.Fatalf("premise wrong: captured %d", r.wallet.captured)
	}

	r.sweep(t)

	if got := r.reload(t, p.ID).State; got != purchase.StateCompleted {
		t.Fatalf("the resumed purchase is %s", got)
	}
	if r.wallet.captured != 1 {
		t.Fatalf("the buyer was charged %d times", r.wallet.captured)
	}
}

func TestACaptureWhoseAnswerWentMissingStillCompletes(t *testing.T) {
	// Same shape, different symptom: the hold is already settled and the
	// wallet says so rather than replaying. That is not a failure — it is the
	// answer to a question this runner already asked.
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")

	// Settle under a different key, so the runner's own key is not a replay
	// and it genuinely meets "already settled".
	if err := r.wallet.Capture(context.Background(),
		"some-other-key", p.HoldID(), "system:creator-revenue", p.Price); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)

	if got := r.reload(t, p.ID).State; got != purchase.StateCompleted {
		t.Fatalf("the purchase is %s; a settled hold must not strand it", got)
	}
	if r.wallet.captured != 1 {
		t.Fatalf("captured %d times", r.wallet.captured)
	}
}

// ── a request that never arrived ───────────────────────────────────────────

func TestAProvisionRequestThatNeverArrivedIsSentAgain(t *testing.T) {
	// State is written before the command it authorises, so a purchase can be
	// in provisioning with nothing ever asked for. Sending it again is the
	// recovery, and it is safe because the key and the server are both stored.
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)

	r.prov.failWith = errors.New("agentmanager is down")
	r.sweep(t) // advances to provisioning, then fails to send

	after := r.reload(t, p.ID)
	if after.State != purchase.StateProvisioning {
		t.Fatalf("the purchase is %s", after.State)
	}
	if r.prov.sent() != 0 {
		t.Fatal("premise wrong: the request should not have gone out")
	}

	r.prov.failWith = nil
	r.sweep(t)

	if r.prov.sent() != 1 {
		t.Fatalf("the request was not re-sent: %d calls", r.prov.sent())
	}
	if r.prov.calls[0].req.ServerID != after.Server {
		t.Errorf("the re-sent request went to %q, not the pinned %q",
			r.prov.calls[0].req.ServerID, after.Server)
	}
	if r.prov.calls[0].key != p.ProvisionKey() {
		t.Errorf("the re-sent request used key %q", r.prov.calls[0].key)
	}
}

func TestAResumedPurchaseIsNotPlacedAgain(t *testing.T) {
	// If placement ran again on resume it could legitimately answer with a
	// different machine — two containers for one purchase, neither billed.
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	pinned := r.reload(t, p.ID).Server

	// The fleet changes underneath: the original server starts draining and a
	// roomier one appears. Placement would now prefer the new one.
	if err := r.store.SaveServer(context.Background(), placement.Server{
		ID: "srv_1", Capacity: 10, MemoryFreeMB: 4096, Draining: true, LastSeen: r.now, Images: echoImages}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveServer(context.Background(), placement.Server{
		ID: "srv_2", Capacity: 100, MemoryFreeMB: 999_999, LastSeen: r.now, Images: echoImages}); err != nil {
		t.Fatal(err)
	}

	r.prov.becomes(instance.ObservedRunning, "")
	r.sweep(t)

	done := r.reload(t, p.ID)
	if done.Server != pinned {
		t.Fatalf("the purchase moved from %q to %q on resume", pinned, done.Server)
	}
	inst, _, err := r.store.InstanceFor(context.Background(), done.Subscription)
	if err != nil {
		t.Fatal(err)
	}
	if string(inst.Server) != pinned {
		t.Fatalf("the instance landed on %q", inst.Server)
	}
}

// ── provisioning that fails ────────────────────────────────────────────────

func TestAnInstanceThatWillNotStartGivesTheMoneyBack(t *testing.T) {
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)

	r.prov.becomes(instance.ObservedFailed, "image pull failed")
	r.sweep(t)

	after := r.reload(t, p.ID)
	if after.State != purchase.StateFailed {
		t.Fatalf("the purchase is %s", after.State)
	}
	if after.Failure != "image pull failed" {
		t.Errorf("the failure says %q", after.Failure)
	}
	if r.wallet.released != 1 {
		t.Fatalf("the hold was released %d times", r.wallet.released)
	}
	if r.wallet.captured != 0 {
		t.Fatal("a purchase that failed must not have been charged")
	}
	if len(r.prov.teardowns) != 1 {
		t.Fatalf("the instance was torn down %d times", len(r.prov.teardowns))
	}
}

// ── waiting too long ───────────────────────────────────────────────────────

func TestAPurchaseThatWaitsTooLongIsEndedAndTheMoneyReturned(t *testing.T) {
	// Money held and not settled is worse for the buyer than either outcome:
	// they can neither use the thing nor spend the funds.
	r := setup(t, saga.Config{StuckAfter: 10 * time.Minute})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	if r.wallet.holds != 1 {
		t.Fatalf("premise wrong: %d holds", r.wallet.holds)
	}

	r.age(t, time.Hour) // the provisioner never answers
	r.sweep(t)

	after := r.reload(t, p.ID)
	if after.State != purchase.StateFailed {
		t.Fatalf("the purchase is %s", after.State)
	}
	if r.wallet.released != 1 {
		t.Fatalf("released %d times", r.wallet.released)
	}
	if len(r.prov.teardowns) != 1 {
		t.Fatal("the container that may be running must be torn down")
	}
}

func TestTheReleaseIsSentEvenWhenNothingWasEverHeld(t *testing.T) {
	// "Believes a hold exists" is exactly what a resumed runner has no
	// reliable knowledge of. Releasing one that does not exist is free;
	// failing to release one that does freezes a balance indefinitely.
	r := setup(t, saga.Config{StuckAfter: time.Minute})
	r.begin(t, "buy_1", "user_1")

	r.age(t, time.Hour)
	r.sweep(t)

	after := r.reload(t, "buy_1")
	if after.State != purchase.StateRefused {
		t.Fatalf("a purchase abandoned before the hold landed should end refused, got %s", after.State)
	}
	if r.wallet.callCount == 0 {
		t.Fatal("the release must be attempted unconditionally")
	}
	if r.wallet.released != 0 {
		t.Fatal("there was nothing to release")
	}
}

func TestARunnersOwnClockCannotAbandonAnything(t *testing.T) {
	// updated_at is written by the database, and every replica of this runner
	// has its own idea of the time. Comparing one against the other means a
	// runner whose clock runs fast abandons healthy purchases and one whose
	// clock runs slow never abandons anything. Only the machine that wrote the
	// timestamp gets to decide.
	r := setup(t, saga.Config{StuckAfter: 10 * time.Minute})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)

	// A wildly wrong clock on this replica.
	r.now = r.now.Add(300 * 24 * time.Hour)
	r.sweep(t)

	after := r.reload(t, p.ID)
	if after.State != purchase.StateProvisioning {
		t.Fatalf("a skewed clock ended the purchase as %s", after.State)
	}
	if r.wallet.released != 0 {
		t.Fatal("a skewed clock released a live hold")
	}

	// The database, asked properly, does end it.
	r.age(t, time.Hour)
	r.sweep(t)
	if got := r.reload(t, p.ID).State; got != purchase.StateFailed {
		t.Fatalf("the purchase is %s", got)
	}
}

func TestAPurchaseWhoseHoldWasAlreadyCapturedIsNotMarkedFailed(t *testing.T) {
	// Ending it as failed would be a lie: the buyer has been charged. Better
	// to leave it alone and let the next pass see the real state.
	r := setup(t, saga.Config{StuckAfter: 10 * time.Minute})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	if err := r.wallet.Capture(context.Background(),
		"another-key", p.HoldID(), "system:creator-revenue", p.Price); err != nil {
		t.Fatal(err)
	}

	r.age(t, time.Hour)
	r.sweep(t)

	after := r.reload(t, p.ID)
	if after.State == purchase.StateFailed {
		t.Fatal("a purchase whose money was taken must not be recorded as failed")
	}
	if after.State != purchase.StateProvisioning {
		t.Fatalf("the purchase is %s", after.State)
	}
}

// ── a wallet that is down ──────────────────────────────────────────────────

func TestAWalletThatIsDownChangesNothing(t *testing.T) {
	// The purchase waits. It is not refused — the buyer's balance has nothing
	// to do with it — and not failed, because nothing has gone wrong that will
	// not fix itself.
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.wallet.failWith = errors.New("nobody is serving svc.v1.wallet.hold")

	r.sweep(t)

	if got := r.reload(t, p.ID).State; got != purchase.StateRequested {
		t.Fatalf("the purchase moved to %s while the wallet was down", got)
	}

	r.wallet.failWith = nil
	r.sweep(t)
	if got := r.reload(t, p.ID).State; got != purchase.StateHeld {
		t.Fatalf("once the wallet came back the purchase should proceed, got %s", got)
	}
}

// ── two runners ────────────────────────────────────────────────────────────

func TestTwoRunnersDoNotBothSettleOnePurchase(t *testing.T) {
	// Several instances run this loop (G-21). The guarded update in the store
	// is what stops them both capturing; this proves the runner does not work
	// around it.
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")

	second, err := saga.New(r.store, r.wallet, r.prov, func() time.Time { return r.now },
		saga.Config{Revenue: "system:creator-revenue"}, quiet())
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for _, runner := range []*saga.Runner{r.runner, second} {
		wg.Add(1)
		go func(run *saga.Runner) {
			defer wg.Done()
			_, _ = run.Sweep(context.Background(), 50)
		}(runner)
	}
	wg.Wait()

	if got := r.reload(t, p.ID).State; got != purchase.StateCompleted {
		t.Fatalf("the purchase is %s", got)
	}
	if r.wallet.captured != 1 {
		t.Fatalf("the buyer was charged %d times", r.wallet.captured)
	}
	var subs int
	if err := r.store.Pool().QueryRow(context.Background(),
		`select count(*) from subscriptions`).Scan(&subs); err != nil {
		t.Fatal(err)
	}
	if subs != 1 {
		t.Fatalf("%d subscriptions were created", subs)
	}
}

// ── one bad purchase must not stop the others ──────────────────────────────

func TestASweepCarriesOnPastAPurchaseItCannotAdvance(t *testing.T) {
	// One purchase whose call failed must not stop the others from
	// progressing. A sweep that stopped at the first error would turn one
	// stuck buyer into an outage for everybody.
	r := setup(t, saga.Config{})
	r.begin(t, "buy_1", "user_1")
	stuck := r.begin(t, "buy_2", "user_2")
	r.begin(t, "buy_3", "user_3")

	r.wallet.failHold[stuck.HoldID()] = errors.New("that one shard is unreachable")
	r.sweep(t)

	if got := r.reload(t, "buy_2").State; got != purchase.StateRequested {
		t.Fatalf("the failing purchase moved to %s", got)
	}
	for _, id := range []purchase.ID{"buy_1", "buy_3"} {
		if got := r.reload(t, id).State; got != purchase.StateHeld {
			t.Fatalf("%s is %s — the sweep stopped at the failure", id, got)
		}
	}

	// And it recovers on its own once the trouble clears.
	delete(r.wallet.failHold, stuck.HoldID())
	r.sweep(t)
	if got := r.reload(t, "buy_2").State; got != purchase.StateHeld {
		t.Fatalf("buy_2 is %s", got)
	}
}

func TestAPaidPurchaseIsNeverTornDownWhileBeingAbandoned(t *testing.T) {
	// The release is what proves a purchase was not paid for. A runner that
	// tore the container down first would, on a hold that turns out to have
	// been captured, have taken someone's money and then deleted the thing
	// they bought.
	r := setup(t, saga.Config{StuckAfter: 10 * time.Minute})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	if err := r.wallet.Capture(context.Background(),
		"another-key", p.HoldID(), "system:creator-revenue", p.Price); err != nil {
		t.Fatal(err)
	}

	r.age(t, time.Hour)
	r.sweep(t)

	if len(r.prov.teardowns) != 0 {
		t.Fatalf("a paid-for instance was torn down: %v", r.prov.teardowns)
	}
}

func TestAnUnclearReleaseLeavesThePurchaseAlone(t *testing.T) {
	// A failed purchase whose funds are still held is a purchase nothing will
	// ever come back to. Better to leave it unfinished, where the sweep keeps
	// finding it, than to write a terminal state over a release that may not
	// have happened.
	r := setup(t, saga.Config{StuckAfter: 10 * time.Minute})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)

	r.wallet.failHold[p.HoldID()] = errors.New("the wallet timed out")
	r.age(t, time.Hour)
	r.sweep(t)

	if got := r.reload(t, p.ID).State; got != purchase.StateProvisioning {
		t.Fatalf("the purchase was ended as %s despite an unclear release", got)
	}

	delete(r.wallet.failHold, p.HoldID())
	r.age(t, time.Hour)
	r.sweep(t)
	after := r.reload(t, p.ID)
	if after.State != purchase.StateFailed {
		t.Fatalf("once the release went through it should end: %s", after.State)
	}
	if r.wallet.released != 1 {
		t.Fatalf("released %d times", r.wallet.released)
	}
}

// ── configuration that must not be guessed ─────────────────────────────────

func TestARunnerWithIncompleteConfigurationDoesNotStart(t *testing.T) {
	// Defaulting the revenue account would mean money quietly landing
	// somewhere nobody chose, which is the one kind of bug that does not
	// announce itself.
	w, p := newWallet(), newProvisioner()

	if _, err := saga.New(nil, nil, nil, nil, saga.Config{Revenue: "x"}, nil); err == nil {
		t.Error("a runner with no dependencies must not start")
	}
	if _, err := saga.New(stubStore{}, w, p, time.Now, saga.Config{}, nil); err == nil {
		t.Error("a runner with no revenue account must not start")
	}
	if _, err := saga.New(stubStore{}, w, p, nil, saga.Config{Revenue: "x"}, nil); err == nil {
		t.Error("a runner with no clock must not start")
	}
	if _, err := saga.New(stubStore{}, w, p, time.Now, saga.Config{Revenue: "x"}, nil); err != nil {
		t.Errorf("a complete runner should start: %v", err)
	}
}

type stubStore struct{ saga.Store }

// ── per-product placement requirements, and whose clock observed_at is ─────

// provisionOnce drives a fresh purchase to the point the request has been
// sent and returns that request.
func provisionOnce(t *testing.T, r *rig) purchase.ProvisionRequest {
	t.Helper()
	r.begin(t, "buy_1", "user_1")
	r.sweep(t) // requested -> held
	r.sweep(t) // held -> provisioning, request sent
	if r.prov.sent() != 1 {
		t.Fatalf("the provisioner saw %d requests", r.prov.sent())
	}
	return r.prov.calls[0].req
}

func TestAVersionsMemoryOverridesTheConfigDefault(t *testing.T) {
	r := setup(t, saga.Config{MemoryMB: 256})
	// srv_1 has 4096 MB free; a build that needs more than that must not fit,
	// proving the version's number, not the default, is what placement used.
	v := r.offer.Version
	v.MemoryMB = 8192
	if err := r.store.SaveVersion(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	if r.prov.sent() != 0 {
		t.Fatal("a build needing 8 GB was placed on a server with 4 GB free")
	}

	v.MemoryMB = 1024
	if err := r.store.SaveVersion(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	if r.prov.sent() != 1 {
		t.Fatalf("the provisioner saw %d requests", r.prov.sent())
	}
	if got := r.prov.calls[0].req.MemoryMB; got != 1024 {
		t.Fatalf("the provision request carried %d MB, want the version's 1024", got)
	}
}

func TestTheConfigMemoryAppliesWhenTheVersionSetsNone(t *testing.T) {
	r := setup(t, saga.Config{MemoryMB: 256})
	if got := provisionOnce(t, r).MemoryMB; got != 256 {
		t.Fatalf("the request carried %d MB, want the default 256", got)
	}
}

func TestAPlansRegionOverridesTheConfigDefault(t *testing.T) {
	ctx := context.Background()
	r := setup(t, saga.Config{Region: "eu"})
	// srv_1 has no region; the default "eu" alone would place nowhere. Two
	// regional servers show which region the plan's value selects.
	for _, srv := range []placement.Server{
		{ID: "srv_eu", Region: "eu", Capacity: 10, MemoryFreeMB: 4096, LastSeen: r.now, Images: echoImages},
		{ID: "srv_de", Region: "de", Capacity: 10, MemoryFreeMB: 4096, LastSeen: r.now, Images: echoImages},
	} {
		if err := r.store.SaveServer(ctx, srv); err != nil {
			t.Fatal(err)
		}
	}
	pl := r.offer.Plan
	pl.Region = "de"
	if err := r.store.SavePlan(ctx, pl); err != nil {
		t.Fatal(err)
	}
	provisionOnce(t, r)
	if got := r.reload(t, "buy_1").Server; got != "srv_de" {
		t.Fatalf("placed on %s, want the plan's region (srv_de)", got)
	}
}

func TestTheConfigRegionAppliesWhenThePlanSetsNone(t *testing.T) {
	ctx := context.Background()
	r := setup(t, saga.Config{Region: "eu"})
	for _, srv := range []placement.Server{
		{ID: "srv_eu", Region: "eu", Capacity: 10, MemoryFreeMB: 4096, LastSeen: r.now, Images: echoImages},
		{ID: "srv_de", Region: "de", Capacity: 10, MemoryFreeMB: 4096, LastSeen: r.now, Images: echoImages},
	} {
		if err := r.store.SaveServer(ctx, srv); err != nil {
			t.Fatal(err)
		}
	}
	provisionOnce(t, r)
	if got := r.reload(t, "buy_1").Server; got != "srv_eu" {
		t.Fatalf("placed on %s, want the default region (srv_eu)", got)
	}
}

func TestAServerWithoutTheVersionsImageIsNeverAskedToRunIt(t *testing.T) {
	ctx := context.Background()
	r := setup(t, saga.Config{})
	// srv_1 is the emptiest after this, but holds nothing.
	if err := r.store.SaveServer(ctx, placement.Server{
		ID: "srv_1", Capacity: 100, MemoryFreeMB: 4096, LastSeen: r.now, Images: []string{"registry/other@sha256:1"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveServer(ctx, placement.Server{
		ID: "srv_2", Capacity: 2, MemoryFreeMB: 4096, LastSeen: r.now, Images: echoImages}); err != nil {
		t.Fatal(err)
	}
	provisionOnce(t, r)
	if got := r.reload(t, "buy_1").Server; got != "srv_2" {
		t.Fatalf("placed on %s, which holds the image? want srv_2", got)
	}
}

func TestCompleteStampsTheAgentsClockNotCreators(t *testing.T) {
	ctx := context.Background()
	r := setup(t, saga.Config{})
	// Creator's clock is an hour ahead of the agent's.
	agent := r.now.Add(-time.Hour)
	r.prov.observedAt = agent

	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t) // held
	r.sweep(t) // provisioning
	r.prov.becomes(instance.ObservedRunning, "")
	r.sweep(t) // completed
	if got := r.reload(t, p.ID); got.State != purchase.StateCompleted {
		t.Fatalf("purchase is %s", got.State)
	}

	inst, err := r.store.Instance(ctx, instance.ID(p.InstanceID()))
	if err != nil {
		t.Fatal(err)
	}
	if !inst.ObservedAt.Equal(agent) {
		t.Fatalf("observed_at is %v, want the agent's %v", inst.ObservedAt, agent)
	}

	// The agent's next heartbeat, by its own clock, is after the stamp and
	// before creator's now. It must be applied, not dropped.
	next := agent.Add(30 * time.Second)
	got, applied, err := r.store.Report(ctx, inst.ID, instance.ObservedFailed, "oom", next)
	if err != nil {
		t.Fatal(err)
	}
	if !applied || got.Observed != instance.ObservedFailed {
		t.Fatalf("the first real heartbeat was thrown away: applied=%v %+v", applied, got)
	}
}

func TestCompleteFallsBackToCreatorsClockWhenTheProvisionerGivesNoTime(t *testing.T) {
	ctx := context.Background()
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")
	r.sweep(t)
	inst, err := r.store.Instance(ctx, instance.ID(p.InstanceID()))
	if err != nil {
		t.Fatal(err)
	}
	if !inst.ObservedAt.Equal(r.now) {
		t.Fatalf("observed_at is %v, want creator's %v", inst.ObservedAt, r.now)
	}
}

// ── a hold that was released must never become a free bot ──────────────────

// releaseBehindTheirBack is what an abandon whose write failed, a wallet-side
// expiry or an operator leaves behind: the hold is released, the purchase row
// still says it is waiting to be captured.
func (r *rig) releaseBehindTheirBack(t *testing.T, holdID string) {
	t.Helper()
	if err := r.wallet.Release(context.Background(), "someone-else:"+holdID, holdID); err != nil {
		t.Fatal(err)
	}
}

func TestAReleasedHoldIsNeverGrantedAsAPaidBot(t *testing.T) {
	r := setup(t, saga.Config{})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")
	r.releaseBehindTheirBack(t, p.HoldID())

	r.sweep(t)

	got := r.reload(t, p.ID)
	if got.State == purchase.StateCompleted {
		t.Fatal("a bot was handed over although the money was released, not captured")
	}
	if got.State != purchase.StateFailed {
		t.Fatalf("the purchase is %s; it must end as failed", got.State)
	}
	if r.wallet.captured != 0 {
		t.Fatalf("captured %d", r.wallet.captured)
	}
}

func TestAReleasedHoldIsNeverGrantedAsAPaidRenewal(t *testing.T) {
	r := setup(t, saga.Config{})
	ctx := context.Background()
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")
	r.sweep(t)
	first := r.reload(t, p.ID)
	sub, _ := r.store.Subscription(ctx, first.Subscription)

	r.now = r.now.Add(10 * 24 * time.Hour)
	ren, err := purchase.NewRenewal("renew_1", sub, r.offer, r.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.Begin(ctx, ren); err != nil {
		t.Fatal(err)
	}
	r.sweep(t) // requested -> held
	r.releaseBehindTheirBack(t, ren.HoldID())
	r.sweep(t)

	if got := r.reload(t, ren.ID); got.State != purchase.StateFailed {
		t.Fatalf("the renewal is %s", got.State)
	}
	after, _ := r.store.Subscription(ctx, sub.ID)
	if !after.ExpiresAt.Equal(sub.ExpiresAt) || after.Renewals != 0 {
		t.Fatalf("an unpaid renewal extended the term: %+v", after)
	}
}

func TestASweepDoesNotAdvanceARowItFailedToAbandon(t *testing.T) {
	r := setup(t, saga.Config{StuckAfter: 10 * time.Minute})
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")

	r.wallet.failRelease = errors.New("the wallet timed out")
	r.age(t, time.Hour)
	r.sweep(t) // abandon fails; the same pass must not also complete it

	if got := r.reload(t, p.ID).State; got != purchase.StateProvisioning {
		t.Fatalf("a row that could not be abandoned moved on in the same pass: %s", got)
	}
}
