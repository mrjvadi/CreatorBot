package walletapi

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

const refundCap = 5 * oneTON

// sale funds a user and has them pay the platform; it returns the sale's id.
func (r *rig) sale(user, minor int64) string {
	r.t.Helper()
	r.user(user, minor)
	r.post(fmt.Sprint("sale", user), "hold.capture",
		AccountFor(userParty(user), money.AssetTON), "system:revenue:TON", minor)
	return r.lastTx()
}

func (r *rig) lastTx() string {
	r.t.Helper()
	var id string
	if err := r.pool.QueryRow(r.ctx, `select transaction_id::text from entries order by seq desc limit 1`).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *rig) refund(tx, key string, minor int64) (walletv1.RefundReply, error) {
	return r.api.AdminRefund(r.ctx, walletv1.RefundRequest{
		Caller: panel(), TransactionID: tx, Minor: minor, Key: "panel:key-" + key, Actor: "user:900", Reason: "bot never started",
	})
}

func refundRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.api.WithRefundCap(refundCap)
	return r
}

func (r *rig) state(tx string) walletv1.RefundState {
	r.t.Helper()
	d, err := r.api.AdminLedgerTx(r.ctx, walletv1.LedgerTxRequest{Caller: panel(), TransactionID: tx})
	if err != nil || d.Refund == nil {
		r.t.Fatalf("state: %+v %v", d, err)
	}
	return *d.Refund
}

func TestRefundMovesMoneyBackAndKeepsTheOriginal(t *testing.T) {
	r := refundRig(t)
	sale := r.sale(1, 3*oneTON)
	done, err := r.refund(sale, "a", oneTON)
	if err != nil || done.Replayed || done.Refund.Amount.Minor() != oneTON {
		t.Fatalf("%+v %v", done, err)
	}
	if r.bal("user:1:TON") != oneTON || r.bal("system:revenue:TON") != 2*oneTON {
		t.Fatalf("balances %d %d", r.bal("user:1:TON"), r.bal("system:revenue:TON"))
	}
	d, err := r.api.AdminLedgerTx(r.ctx, walletv1.LedgerTxRequest{Caller: panel(), TransactionID: done.Refund.TransactionID})
	if err != nil || d.Reason != "admin.refund" || len(d.Sides) != 2 || d.Sides[0].Amount.Minor()+d.Sides[1].Amount.Minor() != 0 {
		t.Fatalf("the refund's transaction: %+v %v", d, err)
	}
	s := r.state(sale)
	if !s.Refundable || s.Received.Minor() != 3*oneTON || s.Refunded.Minor() != oneTON || s.Available.Minor() != 2*oneTON ||
		len(s.Items) != 1 || s.Items[0].Actor != "user:900" || s.Items[0].Reason != "bot never started" {
		t.Fatalf("state %+v", s)
	}
	o, err := r.api.AdminFinanceOverview(r.ctx, walletv1.FinanceOverviewRequest{Caller: panel()})
	if err != nil || o.RevenueRefunds.Minor() != -oneTON || o.Revenue.Minor() != 2*oneTON || o.RevenueSales.Minor() != 3*oneTON {
		t.Fatalf("overview %+v %v", o, err)
	}
	r.books()
}

func TestRefundReplayReturnsTheFirstAndMovesNothing(t *testing.T) {
	r := refundRig(t)
	sale := r.sale(1, 3*oneTON)
	first, err := r.refund(sale, "a", 2*oneTON)
	if err != nil {
		t.Fatal(err)
	}
	// Also after the cap was lowered or turned off: the money already moved.
	r.api.WithRefundCap(0)
	again, err := r.refund(sale, "a", 2*oneTON)
	if err != nil || !again.Replayed || again.Refund.TransactionID != first.Refund.TransactionID {
		t.Fatalf("replay: %+v %v", again, err)
	}
	if r.bal("user:1:TON") != 2*oneTON {
		t.Fatalf("paid twice: %d", r.bal("user:1:TON"))
	}
	// The same key for another amount or another sale is refused.
	_, err = r.refund(sale, "a", oneTON)
	reasonOf(t, err, CodeConflict, walletv1.ReasonKeyReused)
	r.api.WithRefundCap(refundCap)
	other := r.sale(2, 3*oneTON)
	_, err = r.refund(other, "a", 2*oneTON)
	reasonOf(t, err, CodeConflict, walletv1.ReasonKeyReused)
	r.books()
}

func TestRefundNeverAboveTheCapOrWhatIsLeft(t *testing.T) {
	r := refundRig(t)
	big := r.sale(1, 8*oneTON)
	_, err := r.refund(big, "a", 6*oneTON)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonOverRefundCap)
	if _, err := r.refund(big, "b", 4*oneTON); err != nil {
		t.Fatal(err)
	}
	// The cap is for the sale as a whole, so it cannot be split past.
	_, err = r.refund(big, "c", 2*oneTON)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonOverRefundCap)
	if s := r.state(big); s.Available.Minor() != oneTON {
		t.Fatalf("available %d", s.Available.Minor())
	}

	small := r.sale(2, 3*oneTON)
	if _, err := r.refund(small, "d", 2*oneTON); err != nil {
		t.Fatal(err)
	}
	_, err = r.refund(small, "e", oneTON+1)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonOverRefund)
	if _, err := r.refund(small, "f", oneTON); err != nil {
		t.Fatal(err)
	}
	_, err = r.refund(small, "g", 1)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonOverRefund)
	if r.bal("user:2:TON") != 3*oneTON {
		t.Fatalf("%d", r.bal("user:2:TON"))
	}
	r.books()
}

func TestRefundsAreOffWithoutACap(t *testing.T) {
	r := newRig(t)
	sale := r.sale(1, oneTON)
	_, err := r.refund(sale, "a", 1)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonRefundsOff)
	if s := r.state(sale); s.Available.Minor() != 0 || s.Cap.Minor() != 0 || !s.Refundable {
		t.Fatalf("%+v", s)
	}
}

func TestOnlyMoneyPaidToThePlatformIsRefundable(t *testing.T) {
	r := refundRig(t)
	sale := r.sale(1, 3*oneTON)
	done, err := r.refund(sale, "a", oneTON)
	if err != nil {
		t.Fatal(err)
	}
	// A refund cannot be refunded.
	_, err = r.refund(done.Refund.TransactionID, "b", oneTON)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonNotRefundable)

	r.user(2, 2*oneTON)
	deposit := r.lastTx()
	r.post("send", "p2p", "user:2:TON", "user:1:TON", oneTON)
	p2p := r.lastTx()
	r.post("card", "credit.grant", "system:treasury:TON", "system:revenue:TON", oneTON)
	treasury := r.lastTx()
	for name, id := range map[string]string{"a deposit": deposit, "a transfer between users": p2p, "money no user paid": treasury} {
		_, err := r.refund(id, "n"+name, 1)
		reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonNotRefundable)
		if s := r.state(id); s.Refundable || s.Available.Minor() != 0 {
			t.Errorf("%s: %+v", name, s)
		}
	}
	for _, id := range []string{"nope", "00000000-0000-4000-8000-999999999999"} {
		if _, err := r.refund(id, "missing1", 1); err == nil {
			t.Errorf("%s was refunded", id)
		}
	}
	if _, err := r.api.AdminRefund(r.ctx, walletv1.RefundRequest{Caller: caller("walletbot"), TransactionID: sale, Minor: 1, Key: "bot-key-1", Actor: "user:1", Reason: "x"}); err == nil {
		t.Fatal("a bot refunded")
	}
	r.books()
}

// Only the fee of a sent withdrawal reached the platform.
func TestRefundOfAFeeGivesBackOnlyTheFee(t *testing.T) {
	r := refundRig(t)
	r.api.WithRevenueAccount("system:revenue:TON")
	r.user(1, 3*oneTON)
	w, err := r.withdraw("w1", 1, 2*oneTON, goodAddr)
	if err != nil {
		t.Fatal(err)
	}
	r.mustClaim(w.Withdrawal.ID)
	if _, err := r.decide(w.Withdrawal.ID, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionApprove, TxHash: "ab12"}); err != nil {
		t.Fatal(err)
	}
	fee := r.bal("system:revenue:TON")
	if fee <= 0 {
		t.Fatal("no fee was taken")
	}
	var tx string
	if err := r.pool.QueryRow(r.ctx, `select id::text from transactions where reason = 'withdraw.sent'`).Scan(&tx); err != nil {
		t.Fatal(err)
	}
	_, err = r.refund(tx, "a", fee+1)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonOverRefund)
	before := r.bal("user:1:TON")
	if _, err := r.refund(tx, "b", fee); err != nil {
		t.Fatal(err)
	}
	if r.bal("user:1:TON") != before+fee || r.bal("system:revenue:TON") != 0 {
		t.Fatalf("%d", r.bal("user:1:TON"))
	}
	r.books()
}

// together runs fn n times at once.
func together(n int, fn func(i int)) {
	var wg, ready sync.WaitGroup
	start := make(chan struct{})
	ready.Add(n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			fn(i)
		}()
	}
	ready.Wait()
	close(start)
	wg.Wait()
}

func TestConcurrentRefundsNeverPayMoreThanTheSale(t *testing.T) {
	r := refundRig(t)
	for round := range int64(10) {
		sale := r.sale(10+round, 3*oneTON)
		errs := make([]error, 8)
		together(len(errs), func(i int) {
			_, errs[i] = r.refund(sale, sale+string(rune('a'+i)), 2*oneTON)
		})
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
				continue
			}
			reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonOverRefund)
		}
		if ok != 1 || r.bal(fmt.Sprintf("user:%d:TON", 10+round)) != 2*oneTON {
			t.Fatalf("round %d: %d refunds went through", round, ok)
		}
	}
	r.books()
}

func TestConcurrentPressesOfOneButtonMoveMoneyOnce(t *testing.T) {
	r := refundRig(t)
	sale := r.sale(1, 3*oneTON)
	replies, errs := make([]walletv1.RefundReply, 8), make([]error, 8)
	together(len(errs), func(i int) { replies[i], errs[i] = r.refund(sale, "same-key", oneTON) })
	fresh := 0
	for i := range errs {
		if errs[i] != nil || replies[i].Refund.TransactionID != replies[0].Refund.TransactionID {
			t.Fatalf("press %d: %+v %v", i, replies[i], errs[i])
		}
		if !replies[i].Replayed {
			fresh++
		}
	}
	if fresh != 1 || r.bal("user:1:TON") != oneTON {
		t.Fatalf("%d fresh refunds, balance %d", fresh, r.bal("user:1:TON"))
	}
	r.books()
}

func TestTheDatabaseItselfRefusesAnOverRefundAndEdits(t *testing.T) {
	r := refundRig(t)
	sale := r.sale(1, oneTON)
	done, err := r.refund(sale, "a", oneTON)
	if err != nil {
		t.Fatal(err)
	}
	r.post("other", "credit.grant", "system:treasury:TON", "user:1:TON", oneTON)
	for _, q := range []string{
		`insert into refunds (idempotency_key, original_id, transaction_id, minor, actor, reason) values ('x', '` + sale + `', '` + r.lastTx() + `', 1, 'a', 'b')`,
		`insert into refunds (idempotency_key, original_id, transaction_id, minor, actor, reason) values ('y', '` + done.Refund.TransactionID + `', '` + r.lastTx() + `', 1, 'a', 'b')`,
		`update refunds set minor = 1`,
		`delete from refunds`,
	} {
		if _, err := r.pool.Exec(r.ctx, q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
}

// postEntries posts one transaction with any number of sides.
func (r *rig) postEntries(key, reason string, entries []ledger.Entry) {
	r.t.Helper()
	r.seq++
	if _, err := r.st.Post(r.ctx, ledger.Transaction{
		ID: ledger.TxID(fmt.Sprintf("00000000-0000-4000-a000-%012d", r.seq)), IdempotencyKey: key,
		Reason: reason, CreatedAt: r.clock.Now(), Entries: entries,
	}); err != nil {
		r.t.Fatal(err)
	}
}

// A system account paid part: only what the user put in comes back.
func TestRefundNeverAboveWhatThePayerPaid(t *testing.T) {
	r := refundRig(t)
	r.user(1, oneTON)
	amount := func(minor int64) money.Amount {
		a, err := money.New(money.AssetTON, minor)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	r.postEntries("half-gift", "hold.capture", []ledger.Entry{
		{Account: "user:1:TON", Amount: amount(-oneTON)},
		{Account: "system:treasury:TON", Amount: amount(-2 * oneTON)},
		{Account: "system:revenue:TON", Amount: amount(3 * oneTON)},
	})
	sale := r.lastTx()
	if s := r.state(sale); !s.Refundable || s.Received.Minor() != oneTON || s.Available.Minor() != oneTON {
		t.Fatalf("state %+v", s)
	}
	_, err := r.refund(sale, "a", oneTON+1)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonOverRefund)
	// The database holds the same line.
	_, err = r.pool.Exec(r.ctx, `
		insert into refunds (idempotency_key, original_id, transaction_id, minor, actor, reason)
		values ('by-hand', $1, gen_random_uuid(), $2, 'user:900', 'x')`, sale, oneTON+1)
	if err == nil || !strings.Contains(err.Error(), "would exceed") {
		t.Fatalf("the trigger let it in: %v", err)
	}
	if _, err := r.refund(sale, "b", oneTON); err != nil {
		t.Fatal(err)
	}
	if r.bal("user:1:TON") != oneTON {
		t.Fatalf("%d", r.bal("user:1:TON"))
	}
	r.books()
}

func TestRefundTellsThePayerOnceAndRefusesTruncate(t *testing.T) {
	r := refundRig(t)
	sale := r.sale(1, 3*oneTON)
	for range 2 { // the second is a replay
		if _, err := r.refund(sale, "a", oneTON); err != nil {
			t.Fatal(err)
		}
	}
	ns, err := r.api.NoticesClaim(r.ctx, walletv1.NoticesClaimRequest{Caller: caller("walletbot")})
	if err != nil || len(ns.Items) != 1 {
		t.Fatalf("notices %+v %v", ns, err)
	}
	n := ns.Items[0]
	if n.TelegramID != 1 || n.Kind != walletv1.NoticeRefund || n.Payload.Amount.Minor() != oneTON || n.Payload.Reason != "" {
		t.Fatalf("notice %+v", n)
	}
	for _, q := range []string{`truncate refunds`, `truncate transactions cascade`} {
		if _, err := r.pool.Exec(r.ctx, q); err == nil {
			t.Errorf("%s was allowed", q)
		}
	}
}
