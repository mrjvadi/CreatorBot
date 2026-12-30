package api_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/auth"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// scriptedWallet is a wallet whose Transfer can block, fail, or just count.
// Credits are keyed like the real one: a repeated key is a replay.
type scriptedWallet struct {
	mu      sync.Mutex
	credits map[string]int    // distinct keys that were paid
	froms   map[string]string // the account each key was first credited from
	calls   int
	fail    []error       // consumed one per call, in order
	enter   chan struct{} // if set, signalled when Transfer is entered
	hold    chan struct{} // if set, Transfer waits for it to close
}

func newScripted() *scriptedWallet {
	return &scriptedWallet{credits: map[string]int{}, froms: map[string]string{}}
}

func (w *scriptedWallet) Transfer(ctx context.Context, key, from, _ string, _ moneyv1.Positive, _ string) error {
	w.mu.Lock()
	w.calls++
	var err error
	if len(w.fail) > 0 {
		err, w.fail = w.fail[0], w.fail[1:]
	}
	enter, hold := w.enter, w.hold
	w.mu.Unlock()
	if enter != nil {
		enter <- struct{}{}
	}
	if hold != nil {
		<-hold
	}
	if err != nil {
		return err
	}
	w.mu.Lock()
	if _, replay := w.credits[key]; !replay {
		w.froms[key] = from
	}
	w.credits[key] = 1
	w.mu.Unlock()
	return nil
}

func (w *scriptedWallet) paid() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.credits)
}

// withWallet builds an API on the rig's store and a different wallet.
func (r *rig) withWallet(t *testing.T, w api.Wallet) *api.API {
	t.Helper()
	a, err := api.New(r.store, r.runner, w, auth.New("secret", "panel"), func() time.Time { return r.now },
		api.Config{Treasury: "system:treasury"}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (r *rig) newTopup(t *testing.T, user string) store.Topup {
	t.Helper()
	tp, err := r.store.RequestTopup(context.Background(), subscription.UserID("user:"+user), ton(2_000_000_000), "ton", "")
	if err != nil {
		t.Fatal(err)
	}
	return tp
}

func (r *rig) state(t *testing.T, id int64) store.Topup {
	t.Helper()
	tp, err := r.store.Topup(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tp
}

func TestApproveTopupTakesThePathAnOperatorTakes(t *testing.T) {
	r := setup(t)
	w := newScripted()
	a := r.withWallet(t, w)
	ctx := context.Background()
	tp := r.newTopup(t, "1")

	got, err := a.ApproveTopup(ctx, tp.ID, "tonwatch", "ton tx abc")
	if err != nil || got.State != store.TopupApproved || got.DecidedBy != "tonwatch" || got.Note != "ton tx abc" {
		t.Fatalf("%+v %v", got, err)
	}
	if w.paid() != 1 || w.credits[tp.TransferKey()] != 1 {
		t.Fatalf("credits %v", w.credits)
	}
	if _, err := a.ApproveTopup(ctx, tp.ID, "tonwatch", ""); !errors.Is(err, api.ErrTopupDecided) {
		t.Fatalf("second approve: %v", err)
	}
	if w.calls != 1 {
		t.Fatalf("wallet called %d times", w.calls)
	}
	if _, err := a.ApproveTopup(ctx, 987654, "x", ""); err == nil {
		t.Fatal("approved a top-up that does not exist")
	}
}

func TestACreditThatDidNotAnswerStaysCreditingAndIsFinishedByRepeating(t *testing.T) {
	r := setup(t)
	w := newScripted()
	w.fail = []error{errorsv1.New(errorsv1.CodeUnavailable, "wallet down")}
	a := r.withWallet(t, w)
	ctx := context.Background()
	tp := r.newTopup(t, "1")

	if _, err := a.ApproveTopup(ctx, tp.ID, "tonwatch", ""); err == nil {
		t.Fatal("want an error while the wallet is down")
	}
	if s := r.state(t, tp.ID).State; s != store.TopupCrediting {
		t.Fatalf("state %q, want crediting", s)
	}
	// The operator cannot turn a request down while its money may be moving.
	_, err := a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: false, By: "op"})
	if _, reason := code(err); reason != api.ReasonCrediting {
		t.Fatalf("reject of a crediting request: %v", err)
	}
	// An operator's approve click finishes it, with the same key.
	done, err := a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: true, By: "op"})
	if err != nil || done.State != "approved" {
		t.Fatalf("%+v %v", done, err)
	}
	if w.paid() != 1 {
		t.Fatalf("credits %v", w.credits)
	}

	// The watcher's route finishes one too.
	tp2 := r.newTopup(t, "2")
	w.fail = []error{errorsv1.New(errorsv1.CodeDeadlineExceeded, "timeout")}
	_, _ = a.ApproveTopup(ctx, tp2.ID, "tonwatch", "")
	got, err := a.ApproveTopup(ctx, tp2.ID, "tonwatch", "ton tx 2")
	if err != nil || got.State != store.TopupApproved || w.paid() != 2 {
		t.Fatalf("%+v %v credits %v", got, err, w.credits)
	}
}

func TestAPermanentRefusalGivesTheRequestBackWithANote(t *testing.T) {
	r := setup(t)
	w := newScripted()
	w.fail = []error{errorsv1.New(errorsv1.CodeFailedPrecondition, "account closed")}
	a := r.withWallet(t, w)
	ctx := context.Background()
	tp := r.newTopup(t, "1")

	if _, err := a.ApproveTopup(ctx, tp.ID, "tonwatch", ""); !errors.Is(err, api.ErrTopupRefused) {
		t.Fatalf("want ErrTopupRefused, got %v", err)
	}
	got := r.state(t, tp.ID)
	if got.State != store.TopupPending || got.Note == "" || w.paid() != 0 {
		t.Fatalf("%+v credits %v", got, w.credits)
	}
	// Pending again: the operator can reject it now.
	rej, err := a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: false, By: "op", Note: "closed"})
	if err != nil || rej.State != "rejected" {
		t.Fatalf("%+v %v", rej, err)
	}
}

// The bug this guards: approve credits, a reject lands in between, and the
// request ends rejected although the user was paid.
func TestARejectInsideTheCreditWindowCannotLand(t *testing.T) {
	r := setup(t)
	w := newScripted()
	w.enter, w.hold = make(chan struct{}), make(chan struct{})
	a := r.withWallet(t, w)
	ctx := context.Background()
	tp := r.newTopup(t, "1")

	approved := make(chan error, 1)
	go func() {
		_, err := a.ApproveTopup(ctx, tp.ID, "tonwatch", "")
		approved <- err
	}()
	<-w.enter // the approval is inside Transfer: claimed, not yet decided
	if s := r.state(t, tp.ID).State; s != store.TopupCrediting {
		t.Fatalf("state during the credit: %q", s)
	}
	_, err := a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: false, By: "op"})
	if err == nil {
		t.Fatal("a reject landed inside the credit window")
	}
	if _, reason := code(err); reason != api.ReasonCrediting {
		t.Fatalf("reason %v", err)
	}
	close(w.hold)
	if err := <-approved; err != nil {
		t.Fatal(err)
	}
	if got := r.state(t, tp.ID); got.State != store.TopupApproved || w.paid() != 1 {
		t.Fatalf("%+v credits %v", got, w.credits)
	}
}

func TestARejectThatWinsStopsTheApprovalBeforeAnyMoneyMoves(t *testing.T) {
	r := setup(t)
	w := newScripted()
	a := r.withWallet(t, w)
	ctx := context.Background()
	tp := r.newTopup(t, "1")
	if _, err := a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: false, By: "op"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ApproveTopup(ctx, tp.ID, "tonwatch", ""); !errors.Is(err, api.ErrTopupDecided) {
		t.Fatalf("%v", err)
	}
	if w.calls != 0 {
		t.Fatal("money moved for a rejected request")
	}
}

// Many concurrent approve/reject pairs: whatever wins, a rejected request was
// never paid, and an approved one was paid exactly once.
func TestApproveAndRejectRacingNeverPayARejectedRequest(t *testing.T) {
	r := setup(t)
	w := newScripted()
	a := r.withWallet(t, w)
	ctx := context.Background()
	const n = 40
	ids := make([]store.Topup, n)
	for i := range ids {
		ids[i] = r.newTopup(t, fmt.Sprint(100+i))
	}
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(2)
		go func(id int64) { defer wg.Done(); _, _ = a.ApproveTopup(ctx, id, "tonwatch", "") }(ids[i].ID)
		go func(id int64) {
			defer wg.Done()
			_, _ = a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: id, Approve: false, By: "op"})
		}(ids[i].ID)
	}
	wg.Wait()
	var approved, rejected int
	for _, tp := range ids {
		got := r.state(t, tp.ID)
		_, paid := w.credits[tp.TransferKey()]
		switch got.State {
		case store.TopupRejected:
			rejected++
			if paid {
				t.Fatalf("top-up %d is rejected but was paid", tp.ID)
			}
		case store.TopupApproved:
			approved++
			if !paid {
				t.Fatalf("top-up %d is approved but was not paid", tp.ID)
			}
		default:
			t.Fatalf("top-up %d ended %q", tp.ID, got.State)
		}
	}
	t.Logf("approved %d, rejected %d", approved, rejected)
}

func TestOperatorSearchFindsATopupByItsMemo(t *testing.T) {
	r := setup(t)
	tp := r.newTopup(t, "1")
	r.newTopup(t, "2")
	list, err := r.api.AdminTopups(context.Background(), creatorv1.TopupsRequest{Caller: r.hub, Query: tp.Memo})
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != tp.ID || list.Items[0].Memo != tp.Memo {
		t.Fatalf("%+v %v", list, err)
	}
	// Pasted in lower case or upper case: the search is case-insensitive.
	list, _ = r.api.AdminTopups(context.Background(), creatorv1.TopupsRequest{Caller: r.hub, Query: tp.Memo[:8]})
	if len(list.Items) != 1 {
		t.Fatalf("%d", len(list.Items))
	}
}

func (r *rig) newTopupAs(t *testing.T, user, method string, minor int64) store.Topup {
	t.Helper()
	tp, err := r.store.RequestTopup(context.Background(), subscription.UserID("user:"+user), ton(minor), method, "")
	if err != nil {
		t.Fatal(err)
	}
	return tp
}

// The money for an automatic deposit is on chain, so it comes from the outside
// world; a card top-up has no chain behind it and keeps using the treasury.
func TestTheSourceOfACreditFollowsTheMoneyNotTheApprover(t *testing.T) {
	r := setup(t)
	w := newScripted()
	a := r.withWallet(t, w)
	ctx := context.Background()

	// 1. The watcher's approval: chain.
	dep := r.newTopupAs(t, "1", "ton", 2_000_000_000)
	if _, err := a.ApproveTopup(ctx, dep.ID, "tonwatch", ""); err != nil {
		t.Fatal(err)
	}
	// 2. An operator matching a TON transfer by hand: chain too.
	hand := r.newTopupAs(t, "2", "ton", 2_000_000_000)
	if _, err := a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: hand.ID, Approve: true, By: "op"}); err != nil {
		t.Fatal(err)
	}
	// 3. An operator approving a card top-up: treasury.
	card := r.newTopupAs(t, "3", "card", 2_000_000_000)
	if _, err := a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: card.ID, Approve: true, By: "op"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{dep.TransferKey(): "external:ton", hand.TransferKey(): "external:ton", card.TransferKey(): "system:treasury"} {
		if w.froms[id] != want {
			t.Errorf("%s credited from %q, want %q", id, w.froms[id], want)
		}
	}
	for _, id := range []int64{dep.ID, hand.ID, card.ID} {
		if got := r.state(t, id); got.Source == "" {
			t.Errorf("top-up %d has no recorded source", id)
		}
	}
}

// A retry, by the other kind of approver or after a crash, must not switch
// the account the credit is taken from.
func TestARetryKeepsTheAccountTheClaimChose(t *testing.T) {
	r := setup(t)
	w := newScripted()
	w.fail = []error{errorsv1.New(errorsv1.CodeUnavailable, "wallet down")}
	a := r.withWallet(t, w)
	ctx := context.Background()

	// Claimed by an operator as a card top-up (treasury), the wallet is down...
	tp := r.newTopupAs(t, "1", "card", 2_000_000_000)
	_, _ = a.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: true, By: "op"})
	if got := r.state(t, tp.ID); got.State != store.TopupCrediting || got.Source != "system:treasury" {
		t.Fatalf("%+v", got)
	}
	// ...then the watcher's route finishes it: still the treasury, never the chain.
	if _, err := a.ApproveTopup(ctx, tp.ID, "tonwatch", ""); err != nil {
		t.Fatal(err)
	}
	if w.froms[tp.TransferKey()] != "system:treasury" {
		t.Fatalf("credited from %q after a retry", w.froms[tp.TransferKey()])
	}

	// A claim that predates the recorded source was paid from the treasury.
	old := r.newTopupAs(t, "2", "ton", 2_000_000_000)
	if _, err := r.store.ClaimTopup(ctx, old.ID, "system:treasury"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Pool().Exec(ctx, `update topups set source_account = null where id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ApproveTopup(ctx, old.ID, "tonwatch", ""); err != nil {
		t.Fatal(err)
	}
	if w.froms[old.TransferKey()] != "system:treasury" {
		t.Fatalf("a legacy claim was credited from %q", w.froms[old.TransferKey()])
	}
}

func TestOnlyAnOperatorReadsTheDepositList(t *testing.T) {
	r := setup(t)
	a := r.withWallet(t, newScripted()).WithTonWatching(true)
	ctx := context.Background()
	tp := r.newTopupAs(t, "1", "ton", 2_000_000_000)
	pool := r.store.Pool()
	ins := func(hash string, lt int64, outcome string, topup any, amount int64, comment string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `insert into ton_deposits (tx_hash, lt, utime, source, amount_nano, comment, topup_id, outcome, detail, resolved_at)
			values ($1,$2,1700000000,'0:'||repeat('ab',32),$3,$4,$5,$6,'d', now())`, hash, lt, amount, comment, topup, outcome); err != nil {
			t.Fatal(err)
		}
	}
	h := func(c string) string { return strings.Repeat(c, 64) }
	ins(h("1"), 10, "credited", nil, 1, "x")
	ins(h("2"), 20, "underpaid", tp.ID, 5, tp.Memo)
	ins(h("3"), 30, "no_memo", nil, 7, "")
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `delete from ton_deposits; delete from ton_reconciliations`) })

	if _, err := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.ads}); err == nil {
		t.Fatal("a service that is not an operator read the deposit list")
	}
	if _, err := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.edge}); err == nil {
		t.Fatal("the edge read the deposit list")
	}
	if _, err := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.hub, Outcome: "bogus"}); err == nil {
		t.Fatal("an unknown outcome was accepted")
	}

	all, err := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.hub, Outcome: creatorv1.DepositNotCredited, Limit: 10})
	if err != nil || all.Total != 2 || len(all.Items) != 2 || !all.Watching {
		t.Fatalf("%+v %v", all, err)
	}
	if all.Items[0].Hash != h("3") || all.Items[1].TopupID != tp.ID || all.Items[1].Memo != tp.Memo || all.Items[1].Amount.Minor != 5 {
		t.Fatalf("rows %+v", all.Items)
	}
	one, _ := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.hub, Query: strings.ToUpper(tp.Memo[:8]), Limit: 10})
	if one.Total != 1 || one.Items[0].Hash != h("2") {
		t.Fatalf("search by memo: %+v", one)
	}
	byHash, _ := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.hub, Query: "3333", Limit: 10})
	if byHash.Total != 1 {
		t.Fatalf("search by hash: %+v", byHash)
	}
	cr, _ := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.hub, Outcome: creatorv1.DepositCredited})
	if cr.Total != 1 {
		t.Fatalf("credited filter: %+v", cr)
	}

	if err := r.store.SaveTonReconciliation(ctx, store.TonReconciliation{At: r.now, Account: "0:x", OnChain: 9, Credited: 4, Unmatched: 5, Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	got, _ := a.AdminDeposits(ctx, creatorv1.DepositsRequest{Caller: r.hub})
	if got.Reconcile == nil || got.Reconcile.OnChain != 9 || got.Reconcile.Status != "ok" {
		t.Fatalf("reconcile %+v", got.Reconcile)
	}
}
