package store

import (
	"errors"
	"fmt"
	"github.com/mrjvadi/wallet/internal/ledger"
	"sort"
	"sync"
	"testing"
	"time"
)

var noticeT0 = time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

func (f fixture) notices(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.store.pool.QueryRow(f.ctx, `select count(*) from user_notices`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// sentWithdrawal makes a withdrawal and sends it (claim + approve).
func (f fixture) sent(t *testing.T, key string, minor int64) Withdrawal {
	t.Helper()
	w := f.mustRequest(t, key, minor)
	if _, _, err := f.approve(w, "d-"+key, "hash-"+key); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestADecisionWritesItsNoticeInTheSameTransaction(t *testing.T) {
	f := withdrawFixture(t, 20*oneTON)
	w := f.mustRequest(t, "a", 4*oneTON)
	if f.notices(t) != 0 {
		t.Fatal("a request alone announces nothing")
	}
	if _, _, err := f.claim(w, "c1"); err != nil {
		t.Fatal(err)
	}
	if f.notices(t) != 0 {
		t.Fatal("a claim announces nothing")
	}
	if _, replay, err := f.approveOnly(w, "d1", "txh1"); err != nil || replay {
		t.Fatal(err, replay)
	}
	got, err := f.store.ClaimNotices(f.ctx, 10, noticeT0, 2*time.Minute, 5)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	n := got[0]
	if n.TelegramID != 1 || n.Kind != NoticeWithdrawSent || n.Attempts != 1 ||
		n.Payload.WithdrawalID != w.ID || n.Payload.AmountMinor != 4*oneTON || n.Payload.FeeMinor != testFee ||
		n.Payload.PayoutMinor != 4*oneTON-testFee || n.Payload.TxHash != "txh1" || n.Payload.Reason != "" {
		t.Fatalf("%+v", n)
	}

	w2 := f.mustRequest(t, "b", oneTON)
	if _, _, err := f.reject(w2, "d2", "آدرس <نامعتبر>"); err != nil {
		t.Fatal(err)
	}
	got, err = f.store.ClaimNotices(f.ctx, 10, noticeT0, 2*time.Minute, 5)
	if err != nil || len(got) != 1 || got[0].Kind != NoticeWithdrawRejected ||
		got[0].Payload.Reason != "آدرس <نامعتبر>" || got[0].Payload.TxHash != "" || got[0].Payload.WithdrawalID != w2.ID {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestAUsersOwnCancelIsNotAnnounced(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "a", 2*oneTON)
	if _, _, err := f.cancel(1, w, "x"); err != nil {
		t.Fatal(err)
	}
	if f.notices(t) != 0 {
		t.Fatal("a cancel wrote a notice")
	}
}

func TestAReplayedDecisionWritesNoSecondNotice(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "a", 2*oneTON)
	if _, _, err := f.approve(w, "d1", "h"); err != nil {
		t.Fatal(err)
	}
	if _, replay, err := f.approveOnly(w, "d1", "h"); err != nil || !replay {
		t.Fatalf("replay=%v err=%v", replay, err)
	}
	w2 := f.mustRequest(t, "b", oneTON)
	if _, _, err := f.reject(w2, "r1", "no"); err != nil {
		t.Fatal(err)
	}
	if _, replay, err := f.reject(w2, "r1", "no"); err != nil || !replay {
		t.Fatalf("replay=%v err=%v", replay, err)
	}
	if n := f.notices(t); n != 2 {
		t.Fatalf("%d notices, want 2", n)
	}
	// even a direct second write for the same decision is absorbed
	w, _ = f.store.Withdrawal(f.ctx, w.ID)
	tx, _ := f.store.pool.Begin(f.ctx)
	if err := insertNoticeWithin(f.ctx, tx, w, WithdrawSent); err != nil {
		t.Fatal(err)
	}
	_ = tx.Commit(f.ctx)
	if n := f.notices(t); n != 2 {
		t.Fatalf("dedupe failed: %d", n)
	}
}

func TestARolledBackDecisionLeavesNoNotice(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	w := f.mustRequest(t, "a", 2*oneTON)
	if _, _, err := f.claim(w, "c"); err != nil {
		t.Fatal(err)
	}
	// the payout posting fails (no such external account) after the status
	// update and before the notice: the whole decision must vanish.
	_, _, err := f.store.ApproveWithdrawal(f.ctx, Decision{ID: w.ID, DecidedBy: "op", DecideKey: "k", TxHash: "h",
		TxID: ledger.TxID(uuidFor("rollback")), At: time.Now().UTC(), Chain: "chain:nowhere", Revenue: "revenue:ton"})
	if err == nil {
		t.Fatal("expected the decision to fail")
	}
	cur, _ := f.store.Withdrawal(f.ctx, w.ID)
	if cur.Status != WithdrawProcessing {
		t.Fatalf("status %s", cur.Status)
	}
	if f.notices(t) != 0 {
		t.Fatal("a rolled-back decision left a notice")
	}
}

func TestTwoClaimersNeverGetTheSameRow(t *testing.T) {
	f := withdrawFixture(t, 100*oneTON)
	for i := 0; i < 12; i++ {
		f.sent(t, fmt.Sprint("k", i), oneTON)
	}
	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := f.store.ClaimNotices(f.ctx, 5, noticeT0, 2*time.Minute, 5)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			for _, n := range got {
				seen[n.ID]++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	for id, c := range seen {
		if c != 1 {
			t.Errorf("notice %d was handed to %d claimers", id, c)
		}
	}
	// whatever nobody took is still claimable: nothing lost, nothing doubled
	rest, err := f.store.ClaimNotices(f.ctx, 50, noticeT0, 2*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range rest {
		seen[n.ID]++
	}
	if len(seen) != 12 {
		t.Fatalf("%d of 12 notices handed out", len(seen))
	}
	for id, c := range seen {
		if c != 1 {
			t.Errorf("notice %d handed out %d times", id, c)
		}
	}
}

func TestAnExpiredLeaseRedeliversAndAnActiveOneDoesNot(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	f.sent(t, "a", oneTON)
	first, _ := f.store.ClaimNotices(f.ctx, 10, noticeT0, 2*time.Minute, 5)
	if len(first) != 1 || first[0].Attempts != 1 {
		t.Fatalf("%+v", first)
	}
	if again, _ := f.store.ClaimNotices(f.ctx, 10, noticeT0.Add(time.Minute), 2*time.Minute, 5); len(again) != 0 {
		t.Fatalf("handed out inside its lease: %+v", again)
	}
	again, _ := f.store.ClaimNotices(f.ctx, 10, noticeT0.Add(3*time.Minute), 2*time.Minute, 5)
	if len(again) != 1 || again[0].ID != first[0].ID || again[0].Attempts != 2 {
		t.Fatalf("not redelivered: %+v", again)
	}
}

func TestAckIsIdempotentAndTheFirstOutcomeWins(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	f.sent(t, "a", oneTON)
	n, _ := f.store.ClaimNotices(f.ctx, 10, noticeT0, 2*time.Minute, 5)
	id := n[0].ID
	for i := 0; i < 2; i++ {
		st, err := f.store.AckNotice(f.ctx, id, NoticeDelivered, noticeT0, 5)
		if err != nil || st != NoticeDelivered {
			t.Fatalf("%s %v", st, err)
		}
	}
	// a later contradicting ack changes nothing
	if st, err := f.store.AckNotice(f.ctx, id, NoticeDead, noticeT0, 5); err != nil || st != NoticeDelivered {
		t.Fatalf("%s %v", st, err)
	}
	if st, err := f.store.AckNotice(f.ctx, id, NoticeRetry, noticeT0, 5); err != nil || st != NoticeDelivered {
		t.Fatalf("%s %v", st, err)
	}
	if got, _ := f.store.ClaimNotices(f.ctx, 10, noticeT0.Add(time.Hour), 2*time.Minute, 5); len(got) != 0 {
		t.Fatalf("a delivered notice came back: %+v", got)
	}
	if _, err := f.store.AckNotice(f.ctx, 99999, NoticeDelivered, noticeT0, 5); !errors.Is(err, ErrNoticeNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := f.store.AckNotice(f.ctx, id, "maybe", noticeT0, 5); err == nil {
		t.Fatal("unknown outcome accepted")
	}
}

func TestDeadFinishesANoticeAndRetryReleasesTheLease(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	f.sent(t, "a", oneTON)
	f.sent(t, "b", oneTON)
	n, _ := f.store.ClaimNotices(f.ctx, 10, noticeT0, 2*time.Minute, 5)
	if len(n) != 2 {
		t.Fatal(n)
	}
	if st, _ := f.store.AckNotice(f.ctx, n[0].ID, NoticeDead, noticeT0, 5); st != NoticeDead {
		t.Fatal(st)
	}
	if st, _ := f.store.AckNotice(f.ctx, n[1].ID, NoticeRetry, noticeT0, 5); st != "open" {
		t.Fatal(st)
	}
	// the retried one is claimable at once (no waiting out the lease); the dead one never again
	got, _ := f.store.ClaimNotices(f.ctx, 10, noticeT0.Add(time.Second), 2*time.Minute, 5)
	if len(got) != 1 || got[0].ID != n[1].ID || got[0].Attempts != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestTheAttemptCapGivesUp(t *testing.T) {
	f := withdrawFixture(t, 10*oneTON)
	f.sent(t, "a", oneTON)
	const max = 3
	now := noticeT0
	var id int64
	for i := 1; i <= max; i++ {
		got, _ := f.store.ClaimNotices(f.ctx, 10, now, 2*time.Minute, max)
		if len(got) != 1 || got[0].Attempts != i {
			t.Fatalf("attempt %d: %+v", i, got)
		}
		id = got[0].ID
		if i < max {
			if st, _ := f.store.AckNotice(f.ctx, id, NoticeRetry, now, max); st != "open" {
				t.Fatalf("attempt %d: %s", i, st)
			}
		}
		now = now.Add(time.Second)
	}
	// the last attempt asks for a retry, but there are none left
	if st, err := f.store.AckNotice(f.ctx, id, NoticeRetry, now, max); err != nil || st != NoticeDead {
		t.Fatalf("%s %v", st, err)
	}
	if got, _ := f.store.ClaimNotices(f.ctx, 10, now.Add(time.Hour), 2*time.Minute, max); len(got) != 0 {
		t.Fatalf("a dead notice came back: %+v", got)
	}

	// a claimer that crashed on its last attempt never acks: the row is retired on the next claim
	f.sent(t, "b", oneTON)
	for i := 0; i < max; i++ {
		got, _ := f.store.ClaimNotices(f.ctx, 10, now.Add(time.Duration(i+2)*time.Hour), 2*time.Minute, max)
		if len(got) != 1 {
			t.Fatalf("round %d: %+v", i, got)
		}
	}
	if got, _ := f.store.ClaimNotices(f.ctx, 10, now.Add(10*time.Hour), 2*time.Minute, max); len(got) != 0 {
		t.Fatalf("handed out past the cap: %+v", got)
	}
	var dead int
	_ = f.store.pool.QueryRow(f.ctx, `select count(*) from user_notices where outcome = 'dead'`).Scan(&dead)
	if dead != 2 {
		t.Fatalf("%d dead rows, want 2", dead)
	}
}

func TestClaimsComeOldestFirst(t *testing.T) {
	f := withdrawFixture(t, 50*oneTON)
	for i := 0; i < 4; i++ {
		f.sent(t, fmt.Sprint("o", i), oneTON)
	}
	got, _ := f.store.ClaimNotices(f.ctx, 3, noticeT0, 2*time.Minute, 5)
	ids := []int64{}
	for _, n := range got {
		ids = append(ids, n.ID)
	}
	if len(ids) != 3 || !sort.SliceIsSorted(ids, func(i, j int) bool { return ids[i] < ids[j] }) {
		t.Fatalf("%v", ids)
	}
}
