package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

// holdFixture funds user 1 and opens a hold account for them.
func holdFixture(t *testing.T, tonBalance int64) fixture {
	t.Helper()
	f := newFixture(t, tonBalance)
	if err := f.store.OpenAccount(f.ctx, ledger.Account{
		ID: "hold:1:ton", Owner: "1", Asset: money.AssetTON, Type: ledger.TypeHold,
	}); err != nil {
		t.Fatalf("OpenAccount hold: %v", err)
	}
	return f
}

func (f fixture) place(t *testing.T, id string, minor int64) Hold {
	t.Helper()
	h, _, err := f.store.PlaceHold(f.ctx, ledger.HoldID(id), ledger.TxID(uuidFor("place_"+id)),
		"k_place_"+id, "user:1:ton", "hold:1:ton", ton(minor), time.Now().UTC())
	if err != nil {
		t.Fatalf("PlaceHold: %v", err)
	}
	return h
}

func (f fixture) assertHoldsBalance(t *testing.T) {
	t.Helper()
	mismatches, err := f.store.AuditHolds(f.ctx)
	if err != nil {
		t.Fatalf("AuditHolds: %v", err)
	}
	if len(mismatches) != 0 {
		t.Fatalf("reservations and hold accounts disagree: %+v", mismatches)
	}
}

// ── placing ────────────────────────────────────────────────────────────────

func TestAHoldLeavesTheSpendableBalance(t *testing.T) {
	f := holdFixture(t, 10*oneTON)

	h := f.place(t, "h1", 4*oneTON)
	if h.State != ledger.HoldStateHeld {
		t.Fatalf("state = %s", h.State)
	}
	if got := f.balance(t, "user:1:ton"); got != 6*oneTON {
		t.Fatalf("spendable = %d, want 6 TON", got)
	}
	if got := f.balance(t, "hold:1:ton"); got != 4*oneTON {
		t.Fatalf("held = %d, want 4 TON", got)
	}
	f.assertHealthy(t)
	f.assertHoldsBalance(t)
}

func TestHeldFundsCannotBeSpent(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 8*oneTON)

	if _, err := f.post("tx_spend", "k_spend", "purchase", "user:1:ton", "revenue:ton", 3*oneTON); err == nil {
		t.Fatal("held funds must not be spendable")
	}
	if _, err := f.post("tx_ok", "k_ok", "purchase", "user:1:ton", "revenue:ton", 2*oneTON); err != nil {
		t.Fatalf("the unheld remainder must still be spendable: %v", err)
	}
}

func TestPlacingMoreThanTheBalanceFailsAndRecordsNothing(t *testing.T) {
	f := holdFixture(t, 2*oneTON)

	_, _, err := f.store.PlaceHold(f.ctx, "h1", ledger.TxID(uuidFor("p")), "k",
		"user:1:ton", "hold:1:ton", ton(5*oneTON), time.Now().UTC())
	if err == nil {
		t.Fatal("holding more than the balance must fail")
	}
	if _, err := f.store.Hold(f.ctx, "h1"); !errors.Is(err, ErrHoldNotFound) {
		t.Fatal("a failed placement must not leave a hold record behind")
	}
	if got := f.balance(t, "user:1:ton"); got != 2*oneTON {
		t.Fatalf("balance moved: %d", got)
	}
	f.assertHoldsBalance(t)
}

// TestAReplayedPlacementReturnsTheSameReservation is what a resumed saga
// depends on: it re-sends the identical command and gets back what it got the
// first time, rather than opening a second hold against the same balance.
func TestAReplayedPlacementReturnsTheSameReservation(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	first := f.place(t, "h1", 4*oneTON)

	second, replayed, err := f.store.PlaceHold(f.ctx, "h1", ledger.TxID(uuidFor("place_retry")),
		"k_place_retry", "user:1:ton", "hold:1:ton", ton(4*oneTON), time.Now().UTC())
	if err != nil {
		t.Fatalf("a replay must not error: %v", err)
	}
	if !replayed {
		t.Fatal("the second placement must be reported as a replay")
	}
	if second.PlaceTx != first.PlaceTx {
		t.Fatalf("replay returned a different posting: %s vs %s", second.PlaceTx, first.PlaceTx)
	}
	if got := f.balance(t, "hold:1:ton"); got != 4*oneTON {
		t.Fatalf("held = %d: the reservation was placed twice", got)
	}
}

func TestReusingAHoldIDForADifferentAmountIsAConflict(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)

	_, _, err := f.store.PlaceHold(f.ctx, "h1", ledger.TxID(uuidFor("other")), "k_other",
		"user:1:ton", "hold:1:ton", ton(5*oneTON), time.Now().UTC())
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
}

func TestAHoldMustUseAHoldAccount(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	// revenue:ton is a system account. Putting a reservation there would make
	// the funds look spendable again.
	_, _, err := f.store.PlaceHold(f.ctx, "h1", ledger.TxID(uuidFor("p")), "k",
		"user:1:ton", "revenue:ton", ton(oneTON), time.Now().UTC())
	if err == nil {
		t.Fatal("a reservation must land in a hold account")
	}
}

// ── capturing ──────────────────────────────────────────────────────────────

func TestCapturingTheWholeHold(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)

	h, _, err := f.store.CaptureHold(f.ctx, "h1", ledger.TxID(uuidFor("cap")), "k_cap",
		"revenue:ton", ton(4*oneTON), time.Now().UTC())
	if err != nil {
		t.Fatalf("CaptureHold: %v", err)
	}
	if h.State != ledger.HoldStateCaptured || h.Captured.Minor() != 4*oneTON {
		t.Fatalf("hold = %+v", h)
	}
	if got := f.balance(t, "hold:1:ton"); got != 0 {
		t.Fatalf("the hold account must be left at zero, got %d", got)
	}
	if got := f.balance(t, "revenue:ton"); got != 4*oneTON {
		t.Fatalf("revenue = %d", got)
	}
	f.assertHealthy(t)
	f.assertHoldsBalance(t)
}

func TestAPartialCaptureReturnsTheRemainder(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)

	if _, _, err := f.store.CaptureHold(f.ctx, "h1", ledger.TxID(uuidFor("cap")), "k_cap",
		"revenue:ton", ton(1_500_000_000), time.Now().UTC()); err != nil {
		t.Fatalf("CaptureHold: %v", err)
	}

	if got := f.balance(t, "hold:1:ton"); got != 0 {
		t.Fatalf("no value may be stranded in the hold account, got %d", got)
	}
	if got := f.balance(t, "revenue:ton"); got != 1_500_000_000 {
		t.Fatalf("revenue = %d", got)
	}
	// 10 − 4 held, then 2.5 of the hold came back.
	if got := f.balance(t, "user:1:ton"); got != 8_500_000_000 {
		t.Fatalf("owner = %d, want 8.5 TON", got)
	}
	f.assertHealthy(t)
	f.assertHoldsBalance(t)
}

func TestCapturingMoreThanTheHoldFails(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)

	if _, _, err := f.store.CaptureHold(f.ctx, "h1", ledger.TxID(uuidFor("cap")), "k_cap",
		"revenue:ton", ton(4*oneTON+1), time.Now().UTC()); err == nil {
		t.Fatal("capturing more than was held must fail")
	}
	if got := f.balance(t, "hold:1:ton"); got != 4*oneTON {
		t.Fatalf("a failed capture moved funds: %d", got)
	}
}

func TestARetriedCaptureSettlesOnce(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)

	if _, _, err := f.store.CaptureHold(f.ctx, "h1", ledger.TxID(uuidFor("cap")), "k_cap",
		"revenue:ton", ton(4*oneTON), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	// The saga's reply was lost and it retries with the same derived key.
	h, replayed, err := f.store.CaptureHold(f.ctx, "h1", ledger.TxID(uuidFor("cap_retry")), "k_cap_retry",
		"revenue:ton", ton(4*oneTON), time.Now().UTC())
	if err != nil {
		t.Fatalf("a retry of a completed capture must not error: %v", err)
	}
	if !replayed {
		t.Fatal("the retry must be reported as a replay")
	}
	if h.State != ledger.HoldStateCaptured {
		t.Fatalf("state = %s", h.State)
	}
	if got := f.balance(t, "revenue:ton"); got != 4*oneTON {
		t.Fatalf("revenue = %d: the capture was applied twice", got)
	}
}

// ── releasing ──────────────────────────────────────────────────────────────

func TestReleaseReturnsEverything(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)

	h, _, err := f.store.ReleaseHold(f.ctx, "h1", ledger.TxID(uuidFor("rel")), "k_rel", time.Now().UTC())
	if err != nil {
		t.Fatalf("ReleaseHold: %v", err)
	}
	if h.State != ledger.HoldStateReleased {
		t.Fatalf("state = %s", h.State)
	}
	if got := f.balance(t, "user:1:ton"); got != 10*oneTON {
		t.Fatalf("release must restore the full balance, got %d", got)
	}
	if got := f.balance(t, "hold:1:ton"); got != 0 {
		t.Fatalf("hold account = %d", got)
	}
	f.assertHealthy(t)
	f.assertHoldsBalance(t)
}

func TestASettledHoldCannotBeSettledAgainDifferently(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)
	if _, _, err := f.store.ReleaseHold(f.ctx, "h1", ledger.TxID(uuidFor("rel")), "k_rel", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	_, _, err := f.store.CaptureHold(f.ctx, "h1", ledger.TxID(uuidFor("cap")), "k_cap",
		"revenue:ton", ton(4*oneTON), time.Now().UTC())
	if !errors.Is(err, ErrHoldSettled) {
		t.Fatalf("error = %v, want ErrHoldSettled: capturing a released hold would post against funds that are gone", err)
	}
}

func TestSettlingAnUnknownHoldIsAClearError(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	if _, _, err := f.store.ReleaseHold(f.ctx, "nope", ledger.TxID(uuidFor("r")), "k", time.Now().UTC()); !errors.Is(err, ErrHoldNotFound) {
		t.Fatalf("error = %v, want ErrHoldNotFound", err)
	}
}

// ── concurrency ────────────────────────────────────────────────────────────

// TestConcurrentCapturesSettleOnce is the reason the hold row is locked before
// anything is read: two settlements arriving together must not both post.
func TestConcurrentCapturesSettleOnce(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)

	const attempts = 12
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		succeeded int
		replayed  int
		refused   int
	)
	start := make(chan struct{})

	for i := range attempts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, wasReplay, err := f.store.CaptureHold(f.ctx, "h1",
				ledger.TxID(uuidFor(fmt.Sprintf("cap_%d", i))), fmt.Sprintf("k_cap_%d", i),
				"revenue:ton", ton(4*oneTON), time.Now().UTC())
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				refused++
			case wasReplay:
				replayed++
			default:
				succeeded++
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if succeeded != 1 {
		t.Fatalf("the capture posted %d times, want exactly 1", succeeded)
	}
	if succeeded+replayed+refused != attempts {
		t.Fatalf("accounted for %d of %d", succeeded+replayed+refused, attempts)
	}
	if got := f.balance(t, "revenue:ton"); got != 4*oneTON {
		t.Fatalf("revenue = %d: %d concurrent captures settled more than once", got, attempts)
	}
	f.assertHealthy(t)
	f.assertHoldsBalance(t)
}

func TestConcurrentPlacementsOfTheSameHoldReserveOnce(t *testing.T) {
	f := holdFixture(t, 10*oneTON)

	const attempts = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	var placed int
	start := make(chan struct{})

	for i := range attempts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, replayed, err := f.store.PlaceHold(f.ctx, "h1",
				ledger.TxID(uuidFor(fmt.Sprintf("p_%d", i))), "k_place_shared",
				"user:1:ton", "hold:1:ton", ton(4*oneTON), time.Now().UTC())
			mu.Lock()
			defer mu.Unlock()
			if err == nil && !replayed {
				placed++
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if placed != 1 {
		t.Fatalf("the reservation was placed %d times, want 1", placed)
	}
	if got := f.balance(t, "hold:1:ton"); got != 4*oneTON {
		t.Fatalf("held = %d", got)
	}
	f.assertHoldsBalance(t)
}

// ── finding what is stuck ──────────────────────────────────────────────────

func TestOpenHoldsFindsReservationsNobodySettled(t *testing.T) {
	f := holdFixture(t, 10*oneTON)

	// A hold placed well in the past, the way a crashed saga would leave one.
	old := time.Now().UTC().Add(-2 * time.Hour)
	if _, _, err := f.store.PlaceHold(f.ctx, "h_stuck", ledger.TxID(uuidFor("stuck")), "k_stuck",
		"user:1:ton", "hold:1:ton", ton(3*oneTON), old); err != nil {
		t.Fatal(err)
	}
	f.place(t, "h_fresh", 1*oneTON)

	stuck, err := f.store.OpenHolds(f.ctx, time.Hour)
	if err != nil {
		t.Fatalf("OpenHolds: %v", err)
	}
	if len(stuck) != 1 || stuck[0].ID != "h_stuck" {
		t.Fatalf("open holds = %+v, want only the stuck one", stuck)
	}

	// A settled hold is never stuck, however old.
	if _, _, err := f.store.ReleaseHold(f.ctx, "h_stuck", ledger.TxID(uuidFor("rel")), "k_rel", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	stuck, err = f.store.OpenHolds(f.ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(stuck) != 0 {
		t.Fatalf("a settled hold is not stuck: %+v", stuck)
	}
}

func TestAuditHoldsNoticesWhenAHoldAndItsMoneyPartCompany(t *testing.T) {
	f := holdFixture(t, 10*oneTON)
	f.place(t, "h1", 4*oneTON)
	f.assertHoldsBalance(t)

	// Someone with database access deletes the reservation but not the funds.
	if _, err := f.store.pool.Exec(context.Background(),
		`update holds set state = 'released', settle_tx = place_tx, settled_at = now() where id = 'h1'`); err != nil {
		t.Fatalf("tamper: %v", err)
	}

	mismatches, err := f.store.AuditHolds(f.ctx)
	if err != nil {
		t.Fatalf("AuditHolds: %v", err)
	}
	if len(mismatches) != 1 || mismatches[0].Asset != money.AssetTON {
		t.Fatalf("mismatches = %+v, want one for TON", mismatches)
	}
	if mismatches[0].FromHolds != 0 || mismatches[0].FromAccounts != 4*oneTON {
		t.Fatalf("mismatch = %+v: 4 TON sits in a hold account with no reservation", mismatches[0])
	}
}
