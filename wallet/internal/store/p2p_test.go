package store

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

func (f fixture) p2pTx(name, from, to string, minor int64) ledger.Transaction {
	amount := ton(minor)
	debit, _ := amount.Neg()
	return ledger.Transaction{
		ID: ledger.TxID(uuidFor("tx_" + name)), IdempotencyKey: "k_" + name, Reason: "p2p",
		CreatedAt: time.Now().UTC(),
		Entries: []ledger.Entry{
			{Account: ledger.AccountID(from), Amount: debit},
			{Account: ledger.AccountID(to), Amount: amount.Amount()},
		},
	}
}

func (f fixture) p2p(name string, minor, capMinor int64, day time.Time) (ledger.TxID, bool, int64, error) {
	return f.store.P2PTransfer(f.ctx, f.p2pTx(name, "user:1:ton", "user:2:ton", minor), 1, day, ton(minor), capMinor)
}

var today = time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)

func TestP2PMovesMoneyAndConsumesTheCap(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	_, replayed, used, err := f.p2p("a", oneTON, 5*oneTON, today)
	if err != nil || replayed || used != oneTON {
		t.Fatalf("replayed=%v used=%d err=%v", replayed, used, err)
	}
	if f.balance(t, "user:1:ton") != 9*oneTON || f.balance(t, "user:2:ton") != oneTON {
		t.Fatal("the money did not move")
	}
	_, _, used, err = f.p2p("b", 2*oneTON, 5*oneTON, today)
	if err != nil || used != 3*oneTON {
		t.Fatalf("used=%d err=%v", used, err)
	}
	f.assertHealthy(t)
}

func TestAP2PReplayConsumesNothing(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	first, _, _, err := f.p2p("a", oneTON, 5*oneTON, today)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		id, replayed, used, err := f.p2p("a", oneTON, 5*oneTON, today)
		if err != nil || !replayed || id != first || used != oneTON {
			t.Fatalf("replay %d: id=%s replayed=%v used=%d err=%v", i, id, replayed, used, err)
		}
	}
	if f.balance(t, "user:1:ton") != 9*oneTON {
		t.Fatal("a replay moved money again")
	}
	// A replay on the NEXT day must not consume that day's cap either.
	if _, replayed, used, err := f.p2p("a", oneTON, 5*oneTON, today.Add(24*time.Hour)); err != nil || !replayed || used != 0 {
		t.Fatalf("next-day replay: replayed=%v used=%d err=%v", replayed, used, err)
	}
	// The same key for a different amount is a bug in the caller, not a replay.
	if _, _, _, err := f.p2p("a", 2*oneTON, 5*oneTON, today); !errors.Is(err, ErrConflict) {
		t.Fatalf("key reuse: %v", err)
	}
}

func TestARefusedByTheCapMovesNothingAndConsumesNothing(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	if _, _, _, err := f.p2p("a", 4*oneTON, 5*oneTON, today); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := f.p2p("b", 2*oneTON, 5*oneTON, today)
	if !errors.Is(err, ErrDailyCapExceeded) {
		t.Fatalf("got %v, want the cap", err)
	}
	if f.balance(t, "user:1:ton") != 6*oneTON || f.balance(t, "user:2:ton") != 4*oneTON {
		t.Fatal("a refused transfer moved money")
	}
	if used, _ := f.store.P2PUsed(f.ctx, 1, today); used != 4*oneTON {
		t.Fatalf("a refused transfer consumed the cap: %d", used)
	}
	// The refused key can be reused for an affordable amount: nothing recorded it.
	if _, _, used, err := f.p2p("b", oneTON, 5*oneTON, today); err != nil || used != 5*oneTON {
		t.Fatalf("used=%d err=%v", used, err)
	}
	// Exactly at the cap is allowed; one nanoton over is not.
	if _, _, _, err := f.p2p("c", 1, 5*oneTON, today); !errors.Is(err, ErrDailyCapExceeded) {
		t.Fatalf("one nanoton over the cap: %v", err)
	}
	f.assertHealthy(t)
}

func TestAFirstTransferLargerThanTheCapIsRefused(t *testing.T) {
	// The insert path (no row yet for the day) must enforce the cap too, not
	// only the update path.
	f := newFixture(t, 10*oneTON)
	if _, _, _, err := f.p2p("a", 3*oneTON, 2*oneTON, today); !errors.Is(err, ErrDailyCapExceeded) {
		t.Fatalf("got %v", err)
	}
	if f.balance(t, "user:1:ton") != 10*oneTON {
		t.Fatal("money moved")
	}
}

func TestTheCapIsPerUTCDay(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	if _, _, _, err := f.p2p("a", 5*oneTON, 5*oneTON, today); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.p2p("b", oneTON, 5*oneTON, today); !errors.Is(err, ErrDailyCapExceeded) {
		t.Fatalf("same day: %v", err)
	}
	// 23:59:59 and 00:00:00 UTC are different days.
	late := time.Date(2026, 11, 6, 23, 59, 59, 0, time.UTC)
	if _, _, _, err := f.p2p("c", oneTON, 5*oneTON, late); !errors.Is(err, ErrDailyCapExceeded) {
		t.Fatalf("23:59:59 is still the same day: %v", err)
	}
	if _, _, used, err := f.p2p("d", oneTON, 5*oneTON, late.Add(time.Second)); err != nil || used != oneTON {
		t.Fatalf("next day: used=%d err=%v", used, err)
	}
	// A non-UTC clock reading is converted: 2026-11-06 23:30 at UTC-5 is Nov 7 UTC.
	est := time.FixedZone("EST", -5*3600)
	if _, _, used, err := f.p2p("e", oneTON, 5*oneTON, time.Date(2026, 11, 6, 23, 30, 0, 0, est)); err != nil || used != 2*oneTON {
		t.Fatalf("non-UTC time: used=%d err=%v", used, err)
	}
}

func TestInsufficientFundsConsumesNoCap(t *testing.T) {
	f := newFixture(t, oneTON)
	_, _, _, err := f.p2p("a", 2*oneTON, 5*oneTON, today)
	if !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("got %v", err)
	}
	if used, _ := f.store.P2PUsed(f.ctx, 1, today); used != 0 {
		t.Fatalf("cap consumed by a transfer that failed: %d", used)
	}
}

// The property that matters most: concurrent transfers cannot pass the cap
// together. 24 goroutines each try to send 1 TON against a 5 TON cap with
// 100 TON in the account; exactly 5 may succeed.
func TestConcurrentTransfersCannotPassTheCapTogether(t *testing.T) {
	f := newFixture(t, 100*oneTON)
	const workers = 24
	var ok, capped, other atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _, _, err := f.p2p("race_"+string(rune('a'+i)), oneTON, 5*oneTON, today)
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrDailyCapExceeded):
				capped.Add(1)
			default:
				other.Add(1)
				t.Errorf("worker %d: %v", i, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if ok.Load() != 5 || capped.Load() != workers-5 || other.Load() != 0 {
		t.Fatalf("ok=%d capped=%d other=%d, want 5 / %d / 0", ok.Load(), capped.Load(), other.Load(), workers-5)
	}
	if used, _ := f.store.P2PUsed(f.ctx, 1, today); used != 5*oneTON {
		t.Fatalf("usage = %d", used)
	}
	if f.balance(t, "user:1:ton") != 95*oneTON || f.balance(t, "user:2:ton") != 5*oneTON {
		t.Fatal("the money that moved does not match the cap that was consumed")
	}
	f.assertHealthy(t)
}

// The same key sent concurrently is one transfer, one cap consumption.
func TestConcurrentRetriesOfOneKeyConsumeTheCapOnce(t *testing.T) {
	f := newFixture(t, 100*oneTON)
	var wg sync.WaitGroup
	var fresh atomic.Int64
	start := make(chan struct{})
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, replayed, _, err := f.p2p("same", oneTON, 5*oneTON, today)
			if err != nil {
				t.Errorf("%v", err)
				return
			}
			if !replayed {
				fresh.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if fresh.Load() != 1 {
		t.Fatalf("%d calls were the first; exactly one may be", fresh.Load())
	}
	if used, _ := f.store.P2PUsed(f.ctx, 1, today); used != oneTON {
		t.Fatalf("usage = %d, want one transfer", used)
	}
}

func TestTheStatementIsNewestFirstAndPaginates(t *testing.T) {
	f := newFixture(t, 10*oneTON) // entry 1 on user:1 is the deposit
	for _, n := range []string{"a", "b", "c", "d"} {
		if _, _, _, err := f.p2p(n, oneTON/10, 5*oneTON, today); err != nil {
			t.Fatal(err)
		}
	}
	acct := []ledger.AccountID{"user:1:ton"}
	page1, next, err := f.store.Statement(f.ctx, acct, 0, 2)
	if err != nil || len(page1) != 2 || next == 0 {
		t.Fatalf("page1 %d next=%d err=%v", len(page1), next, err)
	}
	if page1[0].Seq <= page1[1].Seq {
		t.Fatal("not newest first")
	}
	if page1[0].Counterparty != "user:2:ton" || page1[0].Reason != "p2p" || page1[0].Amount.Minor() != -oneTON/10 {
		t.Fatalf("%+v", page1[0])
	}
	page2, next2, err := f.store.Statement(f.ctx, acct, next, 2)
	if err != nil || len(page2) != 2 || next2 == 0 || page2[0].Seq >= page1[1].Seq {
		t.Fatalf("page2 %+v next=%d err=%v", page2, next2, err)
	}
	page3, next3, err := f.store.Statement(f.ctx, acct, next2, 2)
	if err != nil || len(page3) != 1 || next3 != 0 || page3[0].Reason != "deposit" {
		t.Fatalf("page3 %+v next=%d err=%v", page3, next3, err)
	}
	// Another user's entries never appear in this user's statement.
	other, _, _ := f.store.Statement(f.ctx, []ledger.AccountID{"user:2:ton"}, 0, 50)
	for _, r := range other {
		if r.Amount.Asset() != money.AssetTON || r.Amount.Minor() < 0 {
			t.Fatalf("%+v", r)
		}
	}
}
