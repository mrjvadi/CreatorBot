package tonwatch

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

type fakeBalance struct {
	st  AccountState
	err error
}

func (f *fakeBalance) AccountState(context.Context, Address) (AccountState, error) {
	return f.st, f.err
}

type fakeCredited struct {
	n   int64
	err error
}

func (f *fakeCredited) ChainCredited(context.Context) (int64, error) { return f.n, f.err }

type recStore struct {
	mu     sync.Mutex
	totals store.TonDepositTotals
	cursor int64
	saved  []store.TonReconciliation
	order  *[]string
}

func (s *recStore) TonDepositTotals(context.Context) (store.TonDepositTotals, error) {
	return s.totals, nil
}
func (s *recStore) TonCursor(context.Context, string) (store.TonCursor, error) {
	return store.TonCursor{LT: s.cursor}, nil
}
func (s *recStore) SaveTonReconciliation(_ context.Context, r store.TonReconciliation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved = append(s.saved, r)
	return nil
}

func recRig(bal *fakeBalance, cred *fakeCredited, st *recStore) *Reconciler {
	r, err := NewReconciler(ReconcileConfig{Account: deposit, BaseTolerance: 50, FeePerDeposit: 10}, bal, cred, st,
		time.Now, quiet())
	if err != nil {
		panic(err)
	}
	return r
}

func TestReconcileOKWithinTheFeeAllowance(t *testing.T) {
	// 3 deposits: 100 + 40 unmatched on chain, 100 credited, 30 gone to fees.
	st := &recStore{totals: store.TonDepositTotals{Count: 3, Unmatched: 40}, cursor: 9}
	res, err := recRig(&fakeBalance{st: AccountState{Balance: 110, LastLT: 9}}, &fakeCredited{n: 100}, st).Once(context.Background())
	if err != nil || res.Status != creatorv1.ReconcileOK {
		t.Fatalf("%+v %v", res, err)
	}
	if res.OnChain != 110 || res.Credited != 100 || res.Unmatched != 40 || res.Difference != -30 || res.Tolerance != 80 || res.Shortfall != 0 {
		t.Fatalf("%+v", res)
	}
	if len(st.saved) != 1 {
		t.Fatalf("saved %d runs", len(st.saved))
	}
}

func TestReconcileFlagsTheLedgerOwingMoreThanTheChainHolds(t *testing.T) {
	st := &recStore{totals: store.TonDepositTotals{Count: 1}}
	res, err := recRig(&fakeBalance{st: AccountState{Balance: 500}}, &fakeCredited{n: 1000}, st).Once(context.Background())
	if err != nil || res.Status != creatorv1.ReconcileShortfall || res.Shortfall != 500 {
		t.Fatalf("%+v %v", res, err)
	}
	// Within the tolerance it is only fees.
	res, _ = recRig(&fakeBalance{st: AccountState{Balance: 960}}, &fakeCredited{n: 1000}, st).Once(context.Background())
	if res.Status == creatorv1.ReconcileShortfall {
		t.Fatalf("a 40 nanoton gap is inside the allowance of 60: %+v", res)
	}
}

func TestReconcileSurplusAndLagging(t *testing.T) {
	st := &recStore{totals: store.TonDepositTotals{Count: 1}, cursor: 10}
	// More on chain than credited + unmatched and the watcher has read everything: unexplained.
	res, _ := recRig(&fakeBalance{st: AccountState{Balance: 1000, LastLT: 10}}, &fakeCredited{n: 100}, st).Once(context.Background())
	if res.Status != creatorv1.ReconcileSurplus || res.Difference != 900 {
		t.Fatalf("%+v", res)
	}
	// The chain is ahead of the watcher's cursor: that is lag, not a finding.
	res, _ = recRig(&fakeBalance{st: AccountState{Balance: 1000, LastLT: 11}}, &fakeCredited{n: 100}, st).Once(context.Background())
	if res.Status != creatorv1.ReconcileLagging {
		t.Fatalf("%+v", res)
	}
	// Unmatched deposits explain a surplus.
	st.totals.Unmatched = 900
	res, _ = recRig(&fakeBalance{st: AccountState{Balance: 1000, LastLT: 10}}, &fakeCredited{n: 100}, st).Once(context.Background())
	if res.Status != creatorv1.ReconcileOK {
		t.Fatalf("%+v", res)
	}
}

func TestReconcileRecordsAFailureAndReturnsIt(t *testing.T) {
	st := &recStore{}
	boom := errors.New("indexer down")
	res, err := recRig(&fakeBalance{err: boom}, &fakeCredited{n: 1}, st).Once(context.Background())
	if err == nil || !errors.Is(err, boom) || res.Status != creatorv1.ReconcileError || len(st.saved) != 1 || !strings.Contains(st.saved[0].Detail, "on-chain balance") {
		t.Fatalf("%+v %v", res, err)
	}
	// A positive chain:ton balance is a ledger bug, not a number to compare.
	res, err = recRig(&fakeBalance{}, &fakeCredited{n: -5}, st).Once(context.Background())
	if err == nil || res.Status != creatorv1.ReconcileError {
		t.Fatalf("%+v %v", res, err)
	}
	// Even with the ledger side down, nothing panics and it is recorded.
	_, err = recRig(&fakeBalance{}, &fakeCredited{err: boom}, st).Once(context.Background())
	if err == nil || len(st.saved) != 3 {
		t.Fatalf("%v saved %d", err, len(st.saved))
	}
}

// The ledger side is read before the chain: a deposit that lands in between
// must never look like money the chain does not hold.
func TestReconcileReadsTheLedgerBeforeTheChain(t *testing.T) {
	var order []string
	st := &recStore{}
	cred := orderedCredited{order: &order}
	bal := orderedBalance{order: &order}
	r, _ := NewReconciler(ReconcileConfig{Account: deposit}, bal, cred, st, time.Now, quiet())
	if _, err := r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "ledger,chain" {
		t.Fatalf("order %v", order)
	}
}

type orderedCredited struct{ order *[]string }

func (o orderedCredited) ChainCredited(context.Context) (int64, error) {
	*o.order = append(*o.order, "ledger")
	return 0, nil
}

type orderedBalance struct{ order *[]string }

func (o orderedBalance) AccountState(context.Context, Address) (AccountState, error) {
	*o.order = append(*o.order, "chain")
	return AccountState{}, nil
}

func TestClientReadsTheBalanceFromAddressInformation(t *testing.T) {
	var gotPath, gotQuery, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotKey = r.URL.Path, r.URL.RawQuery, r.Header.Get("X-API-Key")
		_, _ = w.Write([]byte(`{"balance":"289980055","last_transaction_lt":"98893378000005","status":"active"}`))
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL + "/api/v3", APIKey: "k"}
	st, err := c.AccountState(context.Background(), deposit)
	if err != nil || st.Balance != 289980055 || st.LastLT != 98893378000005 || st.Status != "active" {
		t.Fatalf("%+v %v", st, err)
	}
	if gotPath != "/api/v3/addressInformation" || !strings.Contains(gotQuery, "use_v2=false") || !strings.Contains(gotQuery, "address=") || gotKey != "k" {
		t.Fatalf("%s?%s key=%q", gotPath, gotQuery, gotKey)
	}
	// A never-used address answers an empty last_transaction_lt or none.
	if st, err := decodeAccountState([]byte(`{"balance":"0","status":"nonexist"}`)); err != nil || st.Balance != 0 || st.LastLT != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	for _, bad := range []string{`{"balance":"-1"}`, `{"balance":"x"}`, `nope`, `{"balance":"1","last_transaction_lt":"z"}`} {
		if _, err := decodeAccountState([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A reconcile that fails or panics must not take anything else down: Run keeps going.
func TestRunSurvivesAFailingAndAPanickingRun(t *testing.T) {
	st := &recStore{}
	calls := 0
	bal := panicBalance{n: &calls}
	r, _ := NewReconciler(ReconcileConfig{Account: deposit, Every: time.Millisecond}, bal, &fakeCredited{}, st, time.Now, quiet())
	ctx, cancel := context.WithCancel(context.Background())
	r.sleep = func(ctx context.Context, d time.Duration) error {
		if calls >= 3 {
			cancel()
		}
		return ctx.Err()
	}
	r.Run(ctx)
	if calls < 3 {
		t.Fatalf("only %d runs", calls)
	}
}

type panicBalance struct{ n *int }

func (p panicBalance) AccountState(context.Context, Address) (AccountState, error) {
	*p.n++
	if *p.n%2 == 0 {
		panic("boom")
	}
	return AccountState{}, errors.New("down")
}

// ── withdrawals ────────────────────────────────────────────────────────────

type fakePayouts struct {
	t   PayoutTotals
	err error
	log *[]string
}

func (f fakePayouts) Payouts(context.Context) (PayoutTotals, error) {
	if f.log != nil {
		*f.log = append(*f.log, "payouts")
	}
	return f.t, f.err
}

func payRig(bal *fakeBalance, cred *fakeCredited, st *recStore, p fakePayouts) *Reconciler {
	return recRig(bal, cred, st).WithPayouts(p)
}

// An approved payout is already netted out of what the ledger took from the
// chain (chain:ton moved toward zero), so an address that really paid it out is
// not a shortfall. Only the network fee is unexplained, and the allowance
// scales with the payouts.
func TestAnApprovedPayoutIsNotAShortfall(t *testing.T) {
	st := &recStore{totals: store.TonDepositTotals{Count: 1}, cursor: 9}
	// 1000 deposited, 600 paid out and approved: ledger says 400. The chain
	// holds 400 minus 8 nanoton of network fees for the payout.
	res, err := payRig(&fakeBalance{st: AccountState{Balance: 392, LastLT: 9}}, &fakeCredited{n: 400}, st,
		fakePayouts{t: PayoutTotals{SentCount: 1, SentPayout: 600}}).Once(context.Background())
	if err != nil || res.Status != creatorv1.ReconcileOK {
		t.Fatalf("%+v %v", res, err)
	}
	// Tolerance counts the payout: base 50 + 10 x (1 deposit + 1 payout).
	if res.Tolerance != 70 || res.Credited != 400 {
		t.Fatalf("%+v", res)
	}
	// Many payouts, each leaving a fee behind: still fine, because each widens the allowance.
	res, _ = payRig(&fakeBalance{st: AccountState{Balance: 400 - 95, LastLT: 9}}, &fakeCredited{n: 400}, st,
		fakePayouts{t: PayoutTotals{SentCount: 10, SentPayout: 6000}}).Once(context.Background())
	if res.Status != creatorv1.ReconcileOK {
		t.Fatalf("10 payouts of fees: %+v", res)
	}
}

// The operator sends first and approves after. In between the chain is lower
// than the ledger by the payout, and that is not a loss.
func TestAPayoutSentBeforeItIsApprovedIsCoveredByThePendingRequest(t *testing.T) {
	st := &recStore{totals: store.TonDepositTotals{Count: 1}, cursor: 9}
	bal := &fakeBalance{st: AccountState{Balance: 400, LastLT: 9}} // 600 already gone
	cred := &fakeCredited{n: 1000}

	res, _ := recRig(bal, cred, st).Once(context.Background())
	if res.Status != creatorv1.ReconcileShortfall {
		t.Fatalf("without the totals this is a shortfall: %+v", res)
	}
	res, err := payRig(bal, cred, st, fakePayouts{t: PayoutTotals{PendingPayout: 600}}).Once(context.Background())
	if err != nil || res.Status == creatorv1.ReconcileShortfall {
		t.Fatalf("a pending payout of 600 explains a gap of 600: %+v %v", res, err)
	}
	if res.Shortfall != 600 {
		t.Fatalf("the raw gap is still reported: %+v", res)
	}
}

// An operator paying out with no request behind it must still show.
func TestAPayoutWithNoLedgerEntryStillShows(t *testing.T) {
	st := &recStore{totals: store.TonDepositTotals{Count: 1}, cursor: 9}
	bal := &fakeBalance{st: AccountState{Balance: 400, LastLT: 9}}
	cred := &fakeCredited{n: 1000}

	// No pending request at all.
	res, _ := payRig(bal, cred, st, fakePayouts{}).Once(context.Background())
	if res.Status != creatorv1.ReconcileShortfall || res.Shortfall != 600 {
		t.Fatalf("%+v", res)
	}
	// A pending request of 200 covers 200 of the 600; the other 400 is unexplained.
	res, _ = payRig(bal, cred, st, fakePayouts{t: PayoutTotals{PendingPayout: 200}}).Once(context.Background())
	if res.Status != creatorv1.ReconcileShortfall || !strings.Contains(res.Detail, "pending withdrawals explain at most 200") {
		t.Fatalf("%+v", res)
	}
	// Already-sent payouts do not hide a later unrecorded one.
	res, _ = payRig(bal, cred, st, fakePayouts{t: PayoutTotals{SentCount: 1, SentPayout: 5000}}).Once(context.Background())
	if res.Status != creatorv1.ReconcileShortfall {
		t.Fatalf("%+v", res)
	}
}

// If withdrawals took out more than the chain ever delivered (balance minted by
// card or manual top-ups was withdrawn), chain:ton is positive. That is not a
// ledger bug, it is the known risk, and it must be loud.
func TestMintedBalanceThatWasWithdrawnIsReportedNotHidden(t *testing.T) {
	st := &recStore{totals: store.TonDepositTotals{Count: 1}, cursor: 9}
	var logs strings.Builder
	rec, _ := NewReconciler(ReconcileConfig{Account: deposit, BaseTolerance: 50, FeePerDeposit: 10},
		&fakeBalance{st: AccountState{Balance: 0, LastLT: 9}}, &fakeCredited{n: -300}, st, time.Now, loggerTo(&logs))
	rec.WithPayouts(fakePayouts{t: PayoutTotals{SentCount: 2, SentPayout: 1300}}) // deposits were 1000, payouts 1300
	res, err := rec.Once(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Detail, "300 nanoton more than the chain ever delivered") {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(logs.String(), "PAID OUT EXCEEDS") {
		t.Fatalf("nothing was logged loudly: %s", logs.String())
	}
	// A negative figure the payouts cannot explain is still a ledger bug.
	rec2 := recRig(&fakeBalance{}, &fakeCredited{n: -300}, st).WithPayouts(fakePayouts{t: PayoutTotals{SentPayout: 100}})
	if res, err := rec2.Once(context.Background()); err == nil || res.Status != creatorv1.ReconcileError {
		t.Fatalf("%+v %v", res, err)
	}
	// And without the withdrawal feed at all it is refused as before.
	if res, err := recRig(&fakeBalance{}, &fakeCredited{n: -300}, st).Once(context.Background()); err == nil || res.Status != creatorv1.ReconcileError {
		t.Fatalf("%+v %v", res, err)
	}
}

// Losing the withdrawal totals must not lose the comparison, and must never
// make it more lenient.
func TestWhenTheWithdrawalTotalsFailTheComparisonStillRunsWithNoAllowance(t *testing.T) {
	st := &recStore{totals: store.TonDepositTotals{Count: 1}, cursor: 9}
	res, err := payRig(&fakeBalance{st: AccountState{Balance: 400, LastLT: 9}}, &fakeCredited{n: 1000}, st,
		fakePayouts{err: errors.New("wallet down")}).Once(context.Background())
	if err != nil || res.Status != creatorv1.ReconcileShortfall || !strings.Contains(res.Detail, "withdrawal totals unavailable") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestTheWithdrawalTotalsAreReadBeforeTheLedgerAndTheChain(t *testing.T) {
	var order []string
	st := &recStore{}
	r, _ := NewReconciler(ReconcileConfig{Account: deposit}, orderedBalance{order: &order}, orderedCredited{order: &order}, st, time.Now, quiet())
	r.WithPayouts(fakePayouts{log: &order})
	if _, err := r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "payouts,ledger,chain" {
		t.Fatalf("order %v", order)
	}
}

func loggerTo(w io.Writer) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }
