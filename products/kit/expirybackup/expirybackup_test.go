package expirybackup

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/secretbox"
)

// fakeBot holds customer data incl. money, like uploader wallet balances.
type fakeBot struct {
	users   map[string]int64 // user -> balance
	applied map[string]bool  // idempotency keys
	snapErr error
}

func (f *fakeBot) Snapshot(context.Context) ([]byte, error) {
	if f.snapErr != nil {
		return nil, f.snapErr
	}
	return json.Marshal(f.users)
}

func (f *fakeBot) RestoreSnapshot(_ context.Context, data []byte, meta RestoreMeta) error {
	if f.applied[meta.IdempotencyKey] {
		return nil // replay: nothing changes, money never doubles
	}
	var users map[string]int64
	if err := json.Unmarshal(data, &users); err != nil {
		return err
	}
	// Money restores only into an instance with no wallet money yet.
	for _, bal := range f.users {
		if bal != 0 {
			return errors.New("instance already has wallet money")
		}
	}
	f.users = users
	if f.applied == nil {
		f.applied = map[string]bool{}
	}
	f.applied[meta.IdempotencyKey] = true
	return nil
}

func testBox(t *testing.T) *secretbox.Box {
	t.Helper()
	box, err := secretbox.New(hex.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func testEngine(t *testing.T, bot *fakeBot) (*Engine, *MemStore) {
	t.Helper()
	store := NewMemStore()
	return &Engine{
		InstanceID: "inst-1", Bot: "uploader", Source: bot,
		Store: store, Box: testBox(t),
		Now: func() time.Time { return time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC) },
	}, store
}

// Expiry: paid -> free backs up verified, only then may the service stop;
// renewal restores everything, a second renewal restores nothing twice.
func TestExpiryBackupThenRenewalRestoreNoDoubleMoney(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 500, "u2": 250}}
	e, store := testEngine(t, bot)

	if err := e.GuardStop(ctx); !errors.Is(err, ErrNoVerifiedBackup) {
		t.Fatalf("stop before backup must be refused, got %v", err)
	}
	e.SeedLastPlan(PlanPaid)
	did, err := e.HandlePlan(ctx, PlanFree) // forgot renewal, service stops
	if err != nil || did != "backup" {
		t.Fatalf("expiry: did=%q err=%v", did, err)
	}
	if err := e.GuardStop(ctx); err != nil {
		t.Fatalf("verified backup must allow stop: %v", err)
	}
	rec, err := store.Latest(ctx, "inst-1", "uploader")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rec.Ciphertext), "500") {
		t.Fatal("stored backup must be encrypted, not plaintext")
	}
	if rec.Manifest.RetentionUntil != nil {
		t.Fatal("retention placeholder must never auto-delete")
	}

	bot.users = map[string]int64{} // instance recreated empty on re-charge
	did, err = e.HandlePlan(ctx, PlanPaid)
	if err != nil || did != "restore" {
		t.Fatalf("renewal: did=%q err=%v", did, err)
	}
	if bot.users["u1"] != 500 || bot.users["u2"] != 250 {
		t.Fatalf("data lost on renewal: %v", bot.users)
	}
	// Repeated renewal / replay: no second restore, money not doubled.
	restored, err := e.RestoreOnRenewal(ctx)
	if err != nil || restored {
		t.Fatalf("second restore must be no-op: %v %v", restored, err)
	}
	if bot.users["u1"] != 500 {
		t.Fatalf("money doubled: %v", bot.users)
	}
}

// Corrupt stored backup: restore refused whole, data untouched, kept.
func TestCorruptBackupRefused(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 500}}
	e, store := testEngine(t, bot)
	m, err := e.BackupOnExpiry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := store.Get(ctx, "inst-1", "uploader", m.ID)
	rec.Ciphertext[len(rec.Ciphertext)-1] ^= 0xff
	_ = store.Put(ctx, rec)

	bot.users = map[string]int64{}
	if _, err := e.RestoreOnRenewal(ctx); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt backup must be refused, got %v", err)
	}
	if len(bot.users) != 0 {
		t.Fatalf("corrupt restore must apply nothing: %v", bot.users)
	}
	if _, err := store.Get(ctx, "inst-1", "uploader", m.ID); err != nil {
		t.Fatal("corrupt backup must be kept, not deleted")
	}
}

// Another instance's backup never restores here.
func TestCrossInstanceRefused(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 500}}
	e, store := testEngine(t, bot)
	if _, err := e.BackupOnExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	other := &Engine{
		InstanceID: "inst-2", Bot: "uploader",
		Source: &fakeBot{users: map[string]int64{}},
		Store:  store, Box: e.Box,
	}
	// Even if a buggy store hands over inst-1's record, open() refuses.
	rec, _ := store.Latest(ctx, "inst-1", "uploader")
	if _, err := other.open(rec); !errors.Is(err, ErrCrossInstance) {
		t.Fatalf("cross-instance must be refused, got %v", err)
	}
	restored, err := other.RestoreOnRenewal(ctx)
	if err != nil || restored {
		t.Fatalf("other instance has no backup of its own: %v %v", restored, err)
	}
}

// Backup failure (snapshot error, no key): stop stays refused.
func TestBackupFailureRefusesStop(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 1}, snapErr: errors.New("db down")}
	e, _ := testEngine(t, bot)
	e.SeedLastPlan(PlanPaid)
	if _, err := e.HandlePlan(ctx, PlanFree); err == nil {
		t.Fatal("failed snapshot must error")
	}
	if err := e.GuardStop(ctx); !errors.Is(err, ErrNoVerifiedBackup) {
		t.Fatalf("stop after failed backup must be refused, got %v", err)
	}

	e2, _ := testEngine(t, &fakeBot{users: map[string]int64{"u1": 1}})
	e2.Box = nil // no key: never plaintext
	if _, err := e2.BackupOnExpiry(ctx); !errors.Is(err, secretbox.ErrNoKey) {
		t.Fatalf("keyless backup must be refused, got %v", err)
	}
	if err := e2.GuardStop(ctx); !errors.Is(err, ErrNoVerifiedBackup) {
		t.Fatalf("stop after keyless refusal must be refused, got %v", err)
	}
}

// No backup on renewal is a clean no-op; free at startup backs up nothing.
func TestNoBackupNoOp(t *testing.T) {
	ctx := context.Background()
	e, _ := testEngine(t, &fakeBot{users: map[string]int64{}})
	if did, err := e.HandlePlan(ctx, PlanFree); err != nil || did != "" {
		t.Fatalf("first free observation: did=%q err=%v", did, err)
	}
	if did, err := e.HandlePlan(ctx, PlanPaid); err != nil || did != "" {
		t.Fatalf("renewal without backup: did=%q err=%v", did, err)
	}
}

// A transient snapshot failure must not eat the flip: next free
// observation retries the expiry backup.
func TestExpiryRetryAfterTransientFailure(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 1}, snapErr: errors.New("db blip")}
	e, _ := testEngine(t, bot)
	e.SeedLastPlan(PlanPaid)
	if _, err := e.HandlePlan(ctx, PlanFree); err == nil {
		t.Fatal("first attempt must fail")
	}
	bot.snapErr = nil
	did, err := e.HandlePlan(ctx, PlanFree)
	if err != nil || did != "backup" {
		t.Fatalf("retry must back up: did=%q err=%v", did, err)
	}
	if err := e.GuardStop(ctx); err != nil {
		t.Fatalf("guard after retry: %v", err)
	}
}

// Corrupt newest backup falls back to the older verified one.
func TestCorruptNewestFallsBackToOlder(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 100}}
	e, store := testEngine(t, bot)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	e.Now = func() time.Time { return now }
	if _, err := e.BackupOnExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	bot.users = map[string]int64{"u1": 200}
	now = now.Add(time.Hour)
	m2, err := e.BackupOnExpiry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := store.Get(ctx, "inst-1", "uploader", m2.ID)
	rec.Ciphertext[len(rec.Ciphertext)-1] ^= 0xff
	// direct store tamper bypassing Put guard, as a corrupt disk would
	store.mu.Lock()
	store.byID[m2.ID] = rec
	store.mu.Unlock()

	bot.users = map[string]int64{}
	restored, err := e.RestoreOnRenewal(ctx)
	if err != nil || !restored {
		t.Fatalf("fallback restore: %v %v", restored, err)
	}
	if bot.users["u1"] != 100 {
		t.Fatalf("older verified backup must restore, got %v", bot.users)
	}
}

// Tampering with manifest metadata breaks decryption (AAD binding).
func TestManifestTamperRefused(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 500}}
	e, store := testEngine(t, bot)
	m, err := e.BackupOnExpiry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	rec := store.byID[m.ID]
	rec.Manifest.CreatedAt = rec.Manifest.CreatedAt.AddDate(-1, 0, 0) // rollback attempt
	store.byID[m.ID] = rec
	store.mu.Unlock()
	bot.users = map[string]int64{}
	if _, err := e.RestoreOnRenewal(ctx); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("tampered manifest must be refused, got %v", err)
	}
}

// Concurrent renewals restore once.
func TestConcurrentRestoreOnce(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 500}}
	e, _ := testEngine(t, bot)
	if _, err := e.BackupOnExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	bot.users = map[string]int64{}
	done := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		go func() {
			r, _ := e.RestoreOnRenewal(ctx)
			done <- r
		}()
	}
	count := 0
	for i := 0; i < 2; i++ {
		if <-done {
			count++
		}
	}
	if count != 1 || bot.users["u1"] != 500 {
		t.Fatalf("exactly one restore, money intact: count=%d users=%v", count, bot.users)
	}
}

// Two episodes: restoring the newer backup supersedes the older
// unrestored one; it never resurrects stale balances later.
func TestOlderBackupSupersededAfterNewerRestore(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 100}}
	e, _ := testEngine(t, bot)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	e.Now = func() time.Time { return now }
	if _, err := e.BackupOnExpiry(ctx); err != nil { // A: 100, never restored
		t.Fatal(err)
	}
	bot.users = map[string]int64{"u1": 200}
	now = now.Add(time.Hour)
	if _, err := e.BackupOnExpiry(ctx); err != nil { // B: 200
		t.Fatal(err)
	}
	bot.users = map[string]int64{}
	if restored, err := e.RestoreOnRenewal(ctx); err != nil || !restored || bot.users["u1"] != 200 {
		t.Fatalf("restore B: %v %v %v", restored, err, bot.users)
	}
	bot.users = map[string]int64{}
	if restored, err := e.RestoreOnRenewal(ctx); err != nil || restored {
		t.Fatalf("A must be superseded, not restored: %v %v", restored, err)
	}
}

// Failed restore, then real expiry: a fresh backup is taken and
// GuardStop is earned by it, not by a stale verified backup.
func TestFailedRestoreThenExpiryBacksUpFresh(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 100}}
	e, store := testEngine(t, bot)
	e.SeedLastPlan(PlanPaid)
	if did, err := e.HandlePlan(ctx, PlanFree); err != nil || did != "backup" {
		t.Fatalf("expiry 1: %q %v", did, err)
	}
	// Renewal restore fails: instance already has money (fakeBot guard).
	bot.users = map[string]int64{"u1": 999}
	if _, err := e.HandlePlan(ctx, PlanPaid); err == nil {
		t.Fatal("restore into money instance must fail in fakeBot")
	}
	// Real expiry next: fresh backup of current data must be taken.
	if did, err := e.HandlePlan(ctx, PlanFree); err != nil || did != "backup" {
		t.Fatalf("expiry 2 must back up fresh: %q %v", did, err)
	}
	rec, err := store.Latest(ctx, "inst-1", "uploader")
	if err != nil || !rec.Manifest.Verified {
		t.Fatalf("latest must be verified fresh backup: %+v %v", rec.Manifest, err)
	}
	if err := e.GuardStop(ctx); err != nil {
		t.Fatalf("guard with fresh backup: %v", err)
	}
}

// Stale restore must not roll back live data: episode 1 backup unrestored,
// episode 2 expiry backup fails (service never stops), renewal must not
// restore episode 1 over live v2 data.
func TestStaleBackupNeverRollsBackLiveData(t *testing.T) {
	ctx := context.Background()
	bot := &fakeBot{users: map[string]int64{"u1": 100}}
	e, _ := testEngine(t, bot)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	e.Now = func() time.Time { return now }
	e.SeedLastPlan(PlanPaid)
	if did, err := e.HandlePlan(ctx, PlanFree); err != nil || did != "backup" {
		t.Fatalf("expiry 1: %q %v", did, err)
	}
	// Renewal restore fails (money in place in fakeBot), data stays live.
	bot.users = map[string]int64{"u1": 200}
	if _, err := e.HandlePlan(ctx, PlanPaid); err == nil {
		t.Fatal("restore 1 must fail in fakeBot")
	}
	// Episode 2 expiry: backup fails, service never stops.
	now = now.Add(time.Hour)
	bot.snapErr = errors.New("db down")
	if _, err := e.HandlePlan(ctx, PlanFree); err == nil {
		t.Fatal("expiry 2 backup must fail")
	}
	bot.snapErr = nil
	// Renewal: stale episode-1 backup must be superseded, not restored.
	now = now.Add(time.Hour)
	if did, err := e.HandlePlan(ctx, PlanPaid); err != nil || did != "" {
		t.Fatalf("renewal 2 must restore nothing stale: %q %v", did, err)
	}
	if bot.users["u1"] != 200 {
		t.Fatalf("live data rolled back: %v", bot.users)
	}
}
