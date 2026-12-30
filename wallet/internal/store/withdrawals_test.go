package store

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

const (
	testFee  = oneTON / 20 // 0.05 TON
	testAddr = "EQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAM9c"
)

func withdrawFixture(t *testing.T, tonBalance int64) fixture {
	t.Helper()
	f := holdFixture(t, tonBalance)
	if err := f.store.OpenAccount(f.ctx, ledger.Account{
		ID: "hold:2:ton", Owner: "2", Asset: money.AssetTON, Type: ledger.TypeHold,
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fixture) request(key string, minor int64, maxPending int) (Withdrawal, bool, error) {
	return f.requestFor(1, key, minor, maxPending)
}

func (f fixture) requestFor(user int64, key string, minor int64, maxPending int) (Withdrawal, bool, error) {
	return f.store.CreateWithdrawal(f.ctx, NewWithdrawal{
		TelegramID: user, Owner: ledger.AccountID(fmt.Sprintf("user:%d:ton", user)),
		HoldAccount: ledger.AccountID(fmt.Sprintf("hold:%d:ton", user)),
		Amount:      ton(minor), Fee: testFee, Address: testAddr, RequestKey: key, MaxPending: maxPending,
		HoldTxID: ledger.TxID(uuidFor("wd_hold_" + key)), At: time.Now().UTC(),
	})
}

func (f fixture) mustRequest(t *testing.T, key string, minor int64) Withdrawal {
	t.Helper()
	w, _, err := f.request(key, minor, 100)
	if err != nil {
		t.Fatalf("request %s: %v", key, err)
	}
	return w
}

// approve is what the panel does: claim ("start payout"), then record the hash.
// A claim that is refused ends the call, exactly as it would in the panel.
func (f fixture) approve(w Withdrawal, key, hash string) (Withdrawal, bool, error) {
	if _, _, err := f.claim(w, "claim-"+key); err != nil {
		return Withdrawal{}, false, err
	}
	return f.approveOnly(w, key, hash)
}

func (f fixture) claim(w Withdrawal, key string) (Withdrawal, bool, error) {
	return f.store.ClaimWithdrawal(f.ctx, w.ID, "op", key, time.Now().UTC())
}

func (f fixture) approveOnly(w Withdrawal, key, hash string) (Withdrawal, bool, error) {
	return f.store.ApproveWithdrawal(f.ctx, Decision{
		ID: w.ID, DecidedBy: "op", DecideKey: key, TxHash: hash,
		TxID: ledger.TxID(uuidFor(fmt.Sprintf("wd_sent_%d_%s", w.ID, key))), At: time.Now().UTC(),
		Chain: "chain:ton", Revenue: "revenue:ton",
	})
}

func (f fixture) reject(w Withdrawal, key, reason string) (Withdrawal, bool, error) {
	return f.store.RejectWithdrawal(f.ctx, Decision{
		ID: w.ID, DecidedBy: "op", DecideKey: key, Reason: reason,
		TxID: ledger.TxID(uuidFor(fmt.Sprintf("wd_rej_%d_%s", w.ID, key))), At: time.Now().UTC(),
	})
}

func (f fixture) cancel(user int64, w Withdrawal, name string) (Withdrawal, bool, error) {
	return f.store.CancelWithdrawal(f.ctx, user, w.ID, ledger.TxID(uuidFor(fmt.Sprintf("wd_can_%d_%s", w.ID, name))), time.Now().UTC())
}

// assertWithdrawalBooks is every check that must hold after any sequence of
// withdrawal operations: balances equal entries, hash chains intact, every
// asset sums to zero, holds equal hold accounts, and every withdrawal agrees
// with its hold.
func (f fixture) assertWithdrawalBooks(t *testing.T) {
	t.Helper()
	f.assertHealthy(t)
	f.assertHoldsBalance(t)
	bad, err := f.store.AuditWithdrawals(f.ctx)
	if err != nil || len(bad) != 0 {
		t.Fatalf("withdrawals and their holds disagree: %+v %v", bad, err)
	}
}

func TestARequestHoldsTheAmountAndNothingElse(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)
	if w.Status != WithdrawPending || w.Amount != 4*oneTON || w.Fee != testFee || w.Payout() != 4*oneTON-testFee {
		t.Fatalf("%+v", w)
	}
	if w.HoldID != WithdrawalHoldID(w.ID) {
		t.Fatalf("hold id %s", w.HoldID)
	}
	if f.balance(t, "user:1:ton") != 6*oneTON || f.balance(t, "hold:1:ton") != 4*oneTON {
		t.Fatal("the amount was not moved into the hold")
	}
	if f.balance(t, "chain:ton") != -10*oneTON {
		t.Fatal("a request must not touch the outside world")
	}
	f.assertWithdrawalBooks(t)
}

func TestInsufficientFundsLeavesNoRow(t *testing.T) {
	f := withdrawFixture(t, 3*oneTON)
	_, _, err := f.request("r1", 4*oneTON, 1)
	if !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("got %v", err)
	}
	var n int
	if err := f.store.pool.QueryRow(f.ctx, `select count(*) from withdrawals`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows after a refused request (%v)", n, err)
	}
	if f.balance(t, "user:1:ton") != 3*oneTON || f.balance(t, "hold:1:ton") != 0 {
		t.Fatal("balances changed")
	}
	f.assertWithdrawalBooks(t)
}

func TestARetriedRequestIsTheSameWithdrawal(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	first, replayed, err := f.request("r1", 2*oneTON, 1)
	if err != nil || replayed {
		t.Fatal(err)
	}
	again, replayed, err := f.request("r1", 2*oneTON, 1)
	if err != nil || !replayed || again.ID != first.ID {
		t.Fatalf("replayed=%v id=%d/%d err=%v", replayed, again.ID, first.ID, err)
	}
	if f.balance(t, "hold:1:ton") != 2*oneTON {
		t.Fatal("a retry held the amount twice")
	}
	if _, _, err := f.request("r1", 3*oneTON, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("same key, different amount: %v", err)
	}
	f.assertWithdrawalBooks(t)
}

func TestThePendingLimitIsEnforced(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", oneTON)
	if _, _, err := f.request("r2", oneTON, 1); !errors.Is(err, ErrWithdrawPendingLimit) {
		t.Fatalf("got %v", err)
	}
	if f.balance(t, "hold:1:ton") != oneTON {
		t.Fatal("a refused request held money")
	}
	// Once the first is decided the user may ask again.
	if _, _, err := f.cancel(1, w, "x"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.request("r2", oneTON, 1); err != nil {
		t.Fatalf("after cancel: %v", err)
	}
	// The limit is per user.
	f.transfer(t, "tx_f2", "k_f2", "deposit", "chain:ton", "user:2:ton", 5*oneTON)
	if _, _, err := f.requestFor(2, "u2", oneTON, 1); err != nil {
		t.Fatalf("another user: %v", err)
	}
}

func TestConcurrentRequestsCannotPassThePendingLimit(t *testing.T) {
	f := withdrawFixture(t, 50*oneTON)
	var ok, limited atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _, err := f.request(fmt.Sprintf("c%d", i), oneTON, 1)
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrWithdrawPendingLimit):
				limited.Add(1)
			default:
				t.Errorf("%v", err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if ok.Load() != 1 || limited.Load() != 9 {
		t.Fatalf("ok=%d limited=%d", ok.Load(), limited.Load())
	}
	f.assertWithdrawalBooks(t)
}

// ── approve ────────────────────────────────────────────────────────────────

func TestApproveMovesThePayoutOutAndTheFeeToRevenue(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)

	done, replayed, err := f.approve(w, "d1", "abc123")
	if err != nil || replayed {
		t.Fatalf("replayed=%v err=%v", replayed, err)
	}
	if done.Status != WithdrawSent || done.TxHash != "abc123" || done.DecidedBy != "op" || done.DecidedAt == nil || done.SentTx == "" {
		t.Fatalf("%+v", done)
	}
	if got := f.balance(t, "hold:1:ton"); got != 0 {
		t.Fatalf("the hold still has %d", got)
	}
	if got := f.balance(t, "user:1:ton"); got != 6*oneTON {
		t.Fatalf("user has %d, want 6 TON", got)
	}
	// 4 TON left the user: 3.95 went out of the platform, 0.05 stayed as revenue.
	// chain:ton started at -10 (the deposit) and moved toward zero by the payout.
	if got := f.balance(t, "chain:ton"); got != -10*oneTON+4*oneTON-testFee {
		t.Fatalf("chain:ton = %d", got)
	}
	if got := f.balance(t, "revenue:ton"); got != testFee {
		t.Fatalf("revenue = %d", got)
	}
	f.assertWithdrawalBooks(t)

	h, err := f.store.Hold(f.ctx, w.HoldID)
	if err != nil || h.State != ledger.HoldStateCaptured || h.Captured.Minor() != 4*oneTON {
		t.Fatalf("hold %+v %v", h, err)
	}
}

func TestAZeroFeeSendsEverythingOut(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w, _, err := f.store.CreateWithdrawal(f.ctx, NewWithdrawal{
		TelegramID: 1, Owner: "user:1:ton", HoldAccount: "hold:1:ton", Amount: ton(2 * oneTON), Fee: 0,
		Address: testAddr, RequestKey: "z", MaxPending: 1, HoldTxID: ledger.TxID(uuidFor("z")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.approve(w, "d", "h"); err != nil {
		t.Fatal(err)
	}
	if f.balance(t, "revenue:ton") != 0 || f.balance(t, "chain:ton") != -8*oneTON {
		t.Fatal("wrong postings with a zero fee")
	}
	f.assertWithdrawalBooks(t)
}

func TestADoubleApproveIsRefusedAndTheHoldIsNeverCapturedTwice(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)
	if _, _, err := f.approve(w, "d1", "hash1"); err != nil {
		t.Fatal(err)
	}
	chain, revenue := f.balance(t, "chain:ton"), f.balance(t, "revenue:ton")

	// A different key (and hash): a second decision, refused.
	if _, _, err := f.approve(w, "d2", "hash2"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("second approve: %v", err)
	}
	// The same key with a different hash is not a retry either.
	if _, _, err := f.approve(w, "d1", "hash2"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("same key, other hash: %v", err)
	}
	// The same key and hash is a retry: answered, not repeated.
	if got, replayed, err := f.approve(w, "d1", "hash1"); err != nil || !replayed || got.TxHash != "hash1" {
		t.Fatalf("retry: replayed=%v err=%v", replayed, err)
	}
	if f.balance(t, "chain:ton") != chain || f.balance(t, "revenue:ton") != revenue {
		t.Fatal("a repeated approve moved money again")
	}
	f.assertWithdrawalBooks(t)
}

func TestApproveAfterCancelOrRejectIsRefused(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	c := f.mustRequest(t, "r1", oneTON)
	if _, _, err := f.cancel(1, c, "a"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.approve(c, "d1", "h1"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("approve after cancel: %v", err)
	}
	r := f.mustRequest(t, "r2", oneTON)
	if _, _, err := f.reject(r, "d2", "bad address"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.approve(r, "d3", "h2"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("approve after reject: %v", err)
	}
	// Nothing left the platform.
	if f.balance(t, "chain:ton") != -10*oneTON || f.balance(t, "user:1:ton") != 10*oneTON {
		t.Fatal("money moved on a refused approve")
	}
	f.assertWithdrawalBooks(t)
}

func TestOneTransactionHashSettlesOneWithdrawal(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	a := f.mustRequest(t, "r1", oneTON)
	b := f.mustRequest(t, "r2", oneTON)
	if _, _, err := f.approve(a, "d1", "samehash"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.approve(b, "d2", "samehash"); !errors.Is(err, ErrDuplicateTxHash) {
		t.Fatalf("got %v", err)
	}
	// The refused approval left b as the claim left it: processing, money held, no hash.
	got, err := f.store.Withdrawal(f.ctx, b.ID)
	if err != nil || got.Status != WithdrawProcessing || got.TxHash != "" {
		t.Fatalf("%+v %v", got, err)
	}
	if f.balance(t, "hold:1:ton") != oneTON {
		t.Fatal("the second hold was disturbed")
	}
	// ...and it can still be approved with its real hash.
	if _, _, err := f.approveOnly(b, "d3", "otherhash"); err != nil {
		t.Fatal(err)
	}
	f.assertWithdrawalBooks(t)
}

// ── cancel and reject ──────────────────────────────────────────────────────

func TestCancelReleasesTheHoldAndIsIdempotent(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)
	got, replayed, err := f.cancel(1, w, "a")
	if err != nil || replayed || got.Status != WithdrawCancelled || got.DecidedBy != "user:1" {
		t.Fatalf("%+v replayed=%v err=%v", got, replayed, err)
	}
	if f.balance(t, "user:1:ton") != 10*oneTON || f.balance(t, "hold:1:ton") != 0 {
		t.Fatal("the hold was not released")
	}
	if _, replayed, err := f.cancel(1, w, "b"); err != nil || !replayed {
		t.Fatalf("second cancel: replayed=%v err=%v", replayed, err)
	}
	if f.balance(t, "user:1:ton") != 10*oneTON {
		t.Fatal("a second cancel released twice")
	}
	f.assertWithdrawalBooks(t)
}

func TestOnlyAPendingRequestOfTheOwnerCanBeCancelled(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	f.transfer(t, "tx_f2", "k_f2", "deposit", "chain:ton", "user:2:ton", 5*oneTON)
	w := f.mustRequest(t, "r1", oneTON)

	// Someone else's request looks like it does not exist.
	if _, _, err := f.cancel(2, w, "x"); !errors.Is(err, ErrWithdrawalNotFound) {
		t.Fatalf("other user's cancel: %v", err)
	}
	if _, _, err := f.store.CancelWithdrawal(f.ctx, 1, 9999, ledger.TxID(uuidFor("none")), time.Now()); !errors.Is(err, ErrWithdrawalNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
	if _, _, err := f.approve(w, "d", "h"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.cancel(1, w, "y"); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("cancel after sent: %v", err)
	}
	r := f.mustRequest(t, "r2", oneTON)
	if _, _, err := f.reject(r, "d2", "no"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.cancel(1, r, "z"); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("cancel after reject: %v", err)
	}
	f.assertWithdrawalBooks(t)
}

func TestRejectReleasesTheHoldAndKeepsTheReason(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)
	got, _, err := f.reject(w, "d1", "address is an exchange deposit without memo")
	if err != nil || got.Status != WithdrawRejected || got.RejectReason != "address is an exchange deposit without memo" || got.DecidedBy != "op" {
		t.Fatalf("%+v %v", got, err)
	}
	if f.balance(t, "user:1:ton") != 10*oneTON || f.balance(t, "hold:1:ton") != 0 || f.balance(t, "chain:ton") != -10*oneTON {
		t.Fatal("reject did not give the money back")
	}
	again, err := f.store.Withdrawal(f.ctx, w.ID)
	if err != nil || again.RejectReason == "" {
		t.Fatalf("%+v %v", again, err)
	}
	// A second, different decision is refused; the same one is a retry.
	if _, _, err := f.reject(w, "d2", "other"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("second reject: %v", err)
	}
	if _, replayed, err := f.reject(w, "d1", "address is an exchange deposit without memo"); err != nil || !replayed {
		t.Fatalf("retry: replayed=%v err=%v", replayed, err)
	}
	f.assertWithdrawalBooks(t)
}

// The race the owner asked about: approve and cancel on the same request, at
// the same instant. Exactly one may win, whichever it is, and the books must
// balance either way.
func TestApproveRacingCancelHasExactlyOneOutcome(t *testing.T) {
	f := withdrawFixture(t, 200*oneTON)
	var approved, cancelled int
	for i := 0; i < 40; i++ {
		w := f.mustRequest(t, fmt.Sprintf("race%d", i), oneTON)
		var wg sync.WaitGroup
		var aErr, cErr error
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _, aErr = f.approve(w, "d", fmt.Sprintf("hash%d", i))
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _, cErr = f.cancel(1, w, "c")
		}()
		close(start)
		wg.Wait()

		switch {
		case aErr == nil && errors.Is(cErr, ErrNotCancellable):
			approved++
		case cErr == nil && errors.Is(aErr, ErrAlreadyDecided):
			cancelled++
		default:
			t.Fatalf("iteration %d: approve=%v cancel=%v: not exactly one outcome", i, aErr, cErr)
		}
		got, _ := f.store.Withdrawal(f.ctx, w.ID)
		if (approved+cancelled != i+1) || (got.Status != WithdrawSent && got.Status != WithdrawCancelled) {
			t.Fatalf("iteration %d: status %s", i, got.Status)
		}
	}
	t.Logf("approve won %d, cancel won %d", approved, cancelled)
	// The money that left equals the approvals, to the nanoton.
	if got, want := f.balance(t, "chain:ton"), -200*oneTON+int64(approved)*(oneTON-testFee); got != want {
		t.Fatalf("chain:ton = %d, want %d", got, want)
	}
	if got, want := f.balance(t, "user:1:ton"), 200*oneTON-int64(approved)*oneTON; got != want {
		t.Fatalf("user = %d, want %d", got, want)
	}
	f.assertWithdrawalBooks(t)
}

// Many concurrent decisions on one request (claims, approvals, rejections and
// cancels from different callers): exactly one terminal outcome.
func TestManyConcurrentDecisionsHaveOneWinner(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 2*oneTON)
	var terminal atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	ok := func(err error) bool {
		if err != nil && !errors.Is(err, ErrAlreadyDecided) && !errors.Is(err, ErrNotCancellable) && !errors.Is(err, ErrNotClaimed) {
			t.Errorf("unexpected: %v", err)
		}
		return err == nil
	}
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			switch i % 4 {
			case 0: // claim then approve
				if _, _, err := f.store.ClaimWithdrawal(f.ctx, w.ID, fmt.Sprintf("op%d", i), fmt.Sprintf("c%d", i), time.Now()); ok(err) {
					if _, replayed, err := f.approveOnly(w, fmt.Sprintf("k%d", i), fmt.Sprintf("h%d", i)); ok(err) && !replayed {
						terminal.Add(1)
					}
				}
			case 1: // reject
				if _, replayed, err := f.reject(w, fmt.Sprintf("k%d", i), "no"); ok(err) && !replayed {
					terminal.Add(1)
				}
			case 2: // approve without a claim of its own
				if _, replayed, err := f.approveOnly(w, fmt.Sprintf("k%d", i), fmt.Sprintf("h%d", i)); ok(err) && !replayed {
					terminal.Add(1)
				}
			default: // the user cancels
				if _, replayed, err := f.cancel(1, w, fmt.Sprintf("c%d", i)); ok(err) && !replayed {
					terminal.Add(1)
				}
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if terminal.Load() != 1 {
		t.Fatalf("%d terminal decisions took effect", terminal.Load())
	}
	got, _ := f.store.Withdrawal(f.ctx, w.ID)
	if got.Status == WithdrawPending {
		t.Fatalf("still pending after every worker ran")
	}
	f.assertWithdrawalBooks(t)
}

// ── claim before send: the double-payout fix ───────────────────────────────

func TestAClaimedRequestCannotBeCancelledByTheUser(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)
	got, replayed, err := f.claim(w, "c1")
	if err != nil || replayed || got.Status != WithdrawProcessing || got.ClaimedBy != "op" || got.ClaimedAt == nil || got.DecidedAt != nil {
		t.Fatalf("%+v replayed=%v err=%v", got, replayed, err)
	}
	// The money is still held, nothing moved on a claim.
	if f.balance(t, "hold:1:ton") != 4*oneTON || f.balance(t, "user:1:ton") != 6*oneTON || f.balance(t, "chain:ton") != -10*oneTON {
		t.Fatal("a claim moved money")
	}
	// The scenario of the exploit: the operator has sent the TON, the user cancels.
	if _, _, err := f.cancel(1, w, "a"); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("cancel after claim: %v", err)
	}
	if f.balance(t, "hold:1:ton") != 4*oneTON || f.balance(t, "user:1:ton") != 6*oneTON {
		t.Fatal("the hold was released under the operator")
	}
	// The operator records the hash; the user still holds nothing.
	if _, _, err := f.approveOnly(w, "d1", "hash"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.cancel(1, w, "b"); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("cancel after sent: %v", err)
	}
	if f.balance(t, "user:1:ton") != 6*oneTON {
		t.Fatal("the user kept the money as well as the TON")
	}
	f.assertWithdrawalBooks(t)
}

func TestApprovingAnUnclaimedRequestIsRefused(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)
	if _, _, err := f.approveOnly(w, "d1", "hash"); !errors.Is(err, ErrNotClaimed) {
		t.Fatalf("got %v", err)
	}
	got, _ := f.store.Withdrawal(f.ctx, w.ID)
	if got.Status != WithdrawPending || got.TxHash != "" || f.balance(t, "hold:1:ton") != 4*oneTON || f.balance(t, "chain:ton") != -10*oneTON {
		t.Fatalf("%+v: a refused approval changed something", got)
	}
	// The user can still cancel it: nothing was claimed.
	if _, _, err := f.cancel(1, w, "a"); err != nil {
		t.Fatal(err)
	}
	// Approving a cancelled one is already_decided, not not_claimed.
	if _, _, err := f.approveOnly(w, "d2", "hash2"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("approve after cancel: %v", err)
	}
	f.assertWithdrawalBooks(t)
}

func TestRejectingAClaimedRequestReleasesTheHold(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", 4*oneTON)
	if _, _, err := f.claim(w, "c1"); err != nil {
		t.Fatal(err)
	}
	got, _, err := f.reject(w, "d1", "nothing was sent")
	if err != nil || got.Status != WithdrawRejected || got.ClaimedBy != "op" || got.RejectReason != "nothing was sent" {
		t.Fatalf("%+v %v", got, err)
	}
	if f.balance(t, "user:1:ton") != 10*oneTON || f.balance(t, "hold:1:ton") != 0 || f.balance(t, "chain:ton") != -10*oneTON {
		t.Fatal("the hold was not released")
	}
	// A rejected request cannot be claimed or approved afterwards.
	if _, _, err := f.claim(w, "c2"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("claim after reject: %v", err)
	}
	if _, _, err := f.approveOnly(w, "d2", "h"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("approve after reject: %v", err)
	}
	f.assertWithdrawalBooks(t)
}

func TestARepeatedClaimIsAReplayAndAnotherOperatorIsRefused(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", oneTON)
	first, _, err := f.claim(w, "c1")
	if err != nil {
		t.Fatal(err)
	}
	again, replayed, err := f.claim(w, "c1")
	if err != nil || !replayed || again.ClaimedAt == nil || !again.ClaimedAt.Equal(*first.ClaimedAt) {
		t.Fatalf("replay: %+v replayed=%v err=%v", again, replayed, err)
	}
	// Another operator (or the same one with a new key) finds it taken, and the error says by whom.
	_, _, err = f.store.ClaimWithdrawal(f.ctx, w.ID, "someone else", "c9", time.Now())
	if !errors.Is(err, ErrAlreadyDecided) || !strings.Contains(err.Error(), "claimed by op") {
		t.Fatalf("second operator: %v", err)
	}
	if _, _, err := f.claim(w, "other-key"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("new key: %v", err)
	}
	got, _ := f.store.Withdrawal(f.ctx, w.ID)
	if got.ClaimedBy != "op" || got.ClaimKey != "c1" {
		t.Fatalf("the original claim was overwritten: %+v", got)
	}
	if _, _, err := f.store.ClaimWithdrawal(f.ctx, 9999, "op", "k", time.Now()); !errors.Is(err, ErrWithdrawalNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	f.assertWithdrawalBooks(t)
}

func TestTheClaimedRequestStillCountsAgainstThePendingLimit(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", oneTON)
	if _, _, err := f.claim(w, "c"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.request("r2", oneTON, 1); !errors.Is(err, ErrWithdrawPendingLimit) {
		t.Fatalf("a processing request must count: %v", err)
	}
	if _, _, err := f.reject(w, "d", "no"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.request("r2", oneTON, 1); err != nil {
		t.Fatalf("after the reject: %v", err)
	}
}

// Claim and cancel at the same instant: one wins, whichever it is, and the
// books balance either way. 40 rounds.
func TestClaimRacingCancelHasExactlyOneOutcome(t *testing.T) {
	f := withdrawFixture(t, 200*oneTON)
	var claimed, cancelled int
	for i := 0; i < 40; i++ {
		w := f.mustRequest(t, fmt.Sprintf("claimrace%d", i), oneTON)
		var wg sync.WaitGroup
		var clErr, caErr error
		start := make(chan struct{})
		wg.Add(2)
		go func() { defer wg.Done(); <-start; _, _, clErr = f.claim(w, "c") }()
		go func() { defer wg.Done(); <-start; _, _, caErr = f.cancel(1, w, "x") }()
		close(start)
		wg.Wait()
		got, _ := f.store.Withdrawal(f.ctx, w.ID)
		switch {
		case clErr == nil && errors.Is(caErr, ErrNotCancellable) && got.Status == WithdrawProcessing:
			claimed++
		case caErr == nil && errors.Is(clErr, ErrAlreadyDecided) && got.Status == WithdrawCancelled:
			cancelled++
		default:
			t.Fatalf("round %d: claim=%v cancel=%v status=%s", i, clErr, caErr, got.Status)
		}
		// Settle claimed ones so the next round's pending limit is not hit.
		if got.Status == WithdrawProcessing {
			if _, _, err := f.approveOnly(w, "d", fmt.Sprintf("hash%d", i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("claim won %d, cancel won %d", claimed, cancelled)
	if got, want := f.balance(t, "chain:ton"), int64(-200*oneTON)+int64(claimed)*(oneTON-testFee); got != want {
		t.Fatalf("chain:ton = %d, want %d", got, want)
	}
	if got, want := f.balance(t, "user:1:ton"), int64(200*oneTON)-int64(claimed)*oneTON; got != want {
		t.Fatalf("user = %d, want %d", got, want)
	}
	f.assertWithdrawalBooks(t)
}

// ── the database refuses what the code is not supposed to do ──────────────

func TestNoOneElseCanPostValueToTheOutsideWorld(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)

	// A plain transfer to chain:ton, through the store, like any caller.
	_, err := f.post("leak", "k_leak", "withdraw.sent", "user:1:ton", "chain:ton", oneTON)
	if err == nil || !strings.Contains(err.Error(), "sent withdrawal") {
		t.Fatalf("a transfer to chain:ton was accepted or refused for the wrong reason: %v", err)
	}
	// Claiming to be a withdrawal posting is not enough: no sent row backs it.
	_, err = f.post("leak2", "k_leak2", "withdraw.sent", "user:1:ton", "chain:ton", oneTON)
	if err == nil {
		t.Fatal("a posting labelled withdraw.sent with no sent withdrawal behind it was accepted")
	}
	if f.balance(t, "user:1:ton") != 10*oneTON {
		t.Fatal("money moved")
	}

	// And a real withdrawal's payout cannot be posted with the wrong amount.
	w := f.mustRequest(t, "r1", 2*oneTON)
	if _, _, err := f.claim(w, "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.pool.Exec(f.ctx,
		`update withdrawals set status='sent', tx_hash='h', decided_by='op', decided_at=now(), sent_tx=$2::uuid where id=$1`,
		w.ID, uuidFor("wrong_amount")); err != nil {
		t.Fatal(err)
	}
	_, err = f.store.Post(f.ctx, ledger.Transaction{
		ID: ledger.TxID(uuidFor("wrong_amount")), IdempotencyKey: "k_wrong", Reason: "withdraw.sent", CreatedAt: time.Now().UTC(),
		Entries: []ledger.Entry{
			{Account: "hold:1:ton", Amount: money.MustNew(money.AssetTON, -2*oneTON)},
			{Account: "chain:ton", Amount: money.MustNew(money.AssetTON, 2*oneTON)}, // the fee is missing
		},
	})
	if err == nil {
		t.Fatal("a payout that ignores the fee was accepted")
	}
}

func TestADecidedWithdrawalCannotBeRewrittenOrDeleted(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "r1", oneTON)
	if _, _, err := f.cancel(1, w, "a"); err != nil {
		t.Fatal(err)
	}
	for name, stmt := range map[string]string{
		"revive":       `update withdrawals set status='pending', decided_at=null, decided_by=null where id=$1`,
		"send":         `update withdrawals set status='sent', tx_hash='x', sent_tx='00000000-0000-0000-0000-000000000001' where id=$1`,
		"edit address": `update withdrawals set address='EQother' where id=$1`,
		"delete":       `delete from withdrawals where id=$1`,
	} {
		if _, err := f.store.pool.Exec(f.ctx, stmt, w.ID); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The state machine itself, below the Go code: pending cannot jump to sent,
	// a claimed request cannot be cancelled or un-claimed.
	q := f.mustRequest(t, "r3", oneTON)
	if _, err := f.store.pool.Exec(f.ctx,
		`update withdrawals set status='sent', tx_hash='x', claimed_by='op', claimed_at=now(), decided_by='op', decided_at=now(), sent_tx='00000000-0000-0000-0000-000000000002' where id=$1`, q.ID); err == nil {
		t.Error("pending -> sent directly was accepted")
	}
	if _, _, err := f.claim(q, "cq"); err != nil {
		t.Fatal(err)
	}
	for name, stmt := range map[string]string{
		"processing -> cancelled": `update withdrawals set status='cancelled', decided_by='user:1', decided_at=now() where id=$1`,
		"processing -> pending":   `update withdrawals set status='pending', claimed_by=null, claimed_at=null where id=$1`,
		"change the claimer":      `update withdrawals set claimed_by='thief' where id=$1`,
	} {
		if _, err := f.store.pool.Exec(f.ctx, stmt, q.ID); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A pending request's terms cannot be edited either.
	p := f.mustRequest(t, "r2", oneTON)
	for name, stmt := range map[string]string{
		"raise the amount": `update withdrawals set amount_minor = amount_minor * 2 where id=$1`,
		"change address":   `update withdrawals set address = 'EQother' where id=$1`,
		"zero the fee":     `update withdrawals set fee_minor = 0 where id=$1`,
		"credit asset":     `update withdrawals set asset = 'CREDIT' where id=$1`,
	} {
		if _, err := f.store.pool.Exec(f.ctx, stmt, p.ID); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The table itself refuses the shapes that would lie.
	for name, stmt := range map[string]string{
		"sent without a hash": `insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, status, claimed_by, claimed_at, decided_by, decided_at, sent_tx, request_key, hold_id, created_at) values (1,'TON',10,1,'a','sent','op',now(),'op',now(),'00000000-0000-0000-0000-000000000009','kx','hx',now())`,
		"credit withdrawal":   `insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, request_key, hold_id, created_at) values (1,'CREDIT',10,1,'a','ky','hy',now())`,
		"fee equal to amount": `insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, request_key, hold_id, created_at) values (1,'TON',10,10,'a','kz','hz',now())`,
		"rejected no reason":  `insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, status, decided_by, decided_at, request_key, hold_id, created_at) values (1,'TON',10,1,'a','rejected','op',now(),'kw','hw',now())`,
		"pending but decided": `insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, decided_by, decided_at, request_key, hold_id, created_at) values (1,'TON',10,1,'a','op',now(),'kv','hv',now())`,
	} {
		if _, err := f.store.pool.Exec(f.ctx, stmt); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	f.assertWithdrawalBooks(t)
}

func TestTotalsCountPendingAndSentPayouts(t *testing.T) {
	f := withdrawFixture(t, 20*oneTON)
	a := f.mustRequest(t, "r1", 2*oneTON)
	f.mustRequest(t, "r2", 3*oneTON)
	c := f.mustRequest(t, "r3", oneTON)
	p := f.mustRequest(t, "r4", 4*oneTON)
	if _, _, err := f.claim(p, "cp"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.approve(a, "d", "h"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.cancel(1, c, "c"); err != nil {
		t.Fatal(err)
	}
	got, err := f.store.WithdrawalTotals(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	// "Pending" includes the claimed one: its payout may already be on chain.
	want := WithdrawalTotals{PendingCount: 2, PendingPayout: 7*oneTON - 2*testFee,
		ProcessingCount: 1, ProcessingPayout: 4*oneTON - testFee,
		SentCount: 1, SentPayout: 2*oneTON - testFee}
	if got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}
}

func TestWithdrawalListPaginatesNewestFirstPerUser(t *testing.T) {
	f := withdrawFixture(t, 50*oneTON)
	f.transfer(t, "tx_f2", "k_f2", "deposit", "chain:ton", "user:2:ton", 5*oneTON)
	var ids []int64
	for i := 0; i < 5; i++ {
		ids = append(ids, f.mustRequest(t, fmt.Sprintf("r%d", i), oneTON).ID)
	}
	f.requestFor(2, "other", oneTON, 5)

	p1, next, err := f.store.Withdrawals(f.ctx, WithdrawalFilter{TelegramID: 1, Limit: 2})
	if err != nil || len(p1) != 2 || p1[0].ID != ids[4] || next != ids[3] {
		t.Fatalf("%+v next=%d %v", p1, next, err)
	}
	p3, next, err := f.store.Withdrawals(f.ctx, WithdrawalFilter{TelegramID: 1, Limit: 2, Before: ids[2]})
	if err != nil || len(p3) != 2 || p3[0].ID != ids[1] || next != 0 {
		t.Fatalf("%+v next=%d %v", p3, next, err)
	}
	all, _, _ := f.store.Withdrawals(f.ctx, WithdrawalFilter{Limit: 100})
	if len(all) != 6 {
		t.Fatalf("admin list has %d", len(all))
	}
	if only, _, _ := f.store.Withdrawals(f.ctx, WithdrawalFilter{Status: WithdrawSent}); len(only) != 0 {
		t.Fatal("status filter")
	}
}
