package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// walletFake answers like walletd's operator subjects: the state machine
// pending -> processing -> sent/rejected, replays by idempotency key, and the
// named refusals. It records every key and name it was given.
type walletFake struct {
	*fakeConsole
	mu     sync.Mutex
	rows   map[int64]*walletv1.Withdrawal
	keys   map[string]walletv1.Withdrawal
	hashes map[string]int64
	calls  []string // "claim|key|by", "approve|key|by"
}

func ton(n int64) moneyv1.Amount { return moneyv1.MustNew(moneyv1.AssetTON, n) }

func newWalletFake(fc *fakeConsole) *walletFake {
	w := &walletFake{fakeConsole: fc, rows: map[int64]*walletv1.Withdrawal{}, keys: map[string]walletv1.Withdrawal{}, hashes: map[string]int64{}}
	for _, id := range []int64{1, 2, 3} {
		w.rows[id] = &walletv1.Withdrawal{ID: id, TelegramID: 500 + id, Status: walletv1.WithdrawPending, Amount: ton(2_000_000_000), Fee: ton(100_000_000), Payout: ton(1_900_000_000), Address: "UQ" + strings.Repeat("a", 46), CreatedAt: time.Now()}
	}
	return w
}

func refuse(reason, msg string) error {
	return errorsv1.New(errorsv1.CodeFailedPrecondition, msg).WithReason(reason)
}

func (w *walletFake) AdminWithdrawals(_ context.Context, st string, limit int, before int64) (walletv1.WithdrawalList, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := walletv1.WithdrawalList{}
	for id := int64(1); id <= 3; id++ {
		if r := w.rows[id]; st == "" || r.Status == st {
			out.Items = append(out.Items, *r)
		}
	}
	return out, nil
}

func (w *walletFake) AdminWithdrawClaim(_ context.Context, key string, id int64, by string) (walletv1.WithdrawReply, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, "claim|"+key+"|"+by)
	if prev, ok := w.keys[key]; ok {
		return walletv1.WithdrawReply{Withdrawal: prev, Replayed: true}, nil
	}
	r := w.rows[id]
	if r == nil {
		return walletv1.WithdrawReply{}, errorsv1.New(errorsv1.CodeNotFound, "no such withdrawal").WithReason(walletv1.ReasonWithdrawalNotFound)
	}
	if r.Status != walletv1.WithdrawPending {
		return walletv1.WithdrawReply{}, refuse(walletv1.ReasonAlreadyDecided, "already claimed by "+r.ClaimedBy)
	}
	now := time.Now()
	r.Status, r.ClaimedBy, r.ClaimedAt = walletv1.WithdrawProcessing, by, &now
	w.keys[key] = *r
	return walletv1.WithdrawReply{Withdrawal: *r}, nil
}

func (w *walletFake) AdminWithdrawDecide(_ context.Context, d console.WithdrawDecision) (walletv1.WithdrawReply, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, d.Decision+"|"+d.Key+"|"+d.By)
	if prev, ok := w.keys[d.Key]; ok {
		return walletv1.WithdrawReply{Withdrawal: prev, Replayed: true}, nil
	}
	r := w.rows[d.ID]
	if r == nil {
		return walletv1.WithdrawReply{}, errorsv1.New(errorsv1.CodeNotFound, "no such withdrawal").WithReason(walletv1.ReasonWithdrawalNotFound)
	}
	switch {
	case r.Status == walletv1.WithdrawSent || r.Status == walletv1.WithdrawRejected:
		return walletv1.WithdrawReply{}, refuse(walletv1.ReasonAlreadyDecided, "already decided by "+r.DecidedBy)
	case d.Decision == walletv1.DecisionApprove && r.Status != walletv1.WithdrawProcessing:
		return walletv1.WithdrawReply{}, refuse(walletv1.ReasonNotClaimed, "claim it first")
	case d.Decision == walletv1.DecisionApprove && w.hashes[d.TxHash] != 0:
		return walletv1.WithdrawReply{}, refuse(walletv1.ReasonDuplicateTxHash, "that hash settles another withdrawal")
	}
	if d.Decision == walletv1.DecisionApprove {
		r.Status, r.TxHash = walletv1.WithdrawSent, d.TxHash
		w.hashes[d.TxHash] = d.ID
	} else {
		r.Status, r.RejectReason = walletv1.WithdrawRejected, d.Reason
	}
	r.DecidedBy = d.By
	w.keys[d.Key] = *r
	return walletv1.WithdrawReply{Withdrawal: *r}, nil
}

func (w *walletFake) AdminWithdrawTotals(context.Context) (walletv1.AdminWithdrawTotals, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var t walletv1.AdminWithdrawTotals
	t.PendingPayout, t.ProcessingPayout, t.SentPayout = ton(0), ton(0), ton(0)
	for _, r := range w.rows {
		switch r.Status {
		case walletv1.WithdrawPending:
			t.PendingCount++
		case walletv1.WithdrawProcessing:
			t.PendingCount++
			t.ProcessingCount++
		case walletv1.WithdrawSent:
			t.SentCount++
		}
	}
	return t, nil
}

func (w *walletFake) UserStatement(_ context.Context, tg int64, limit int) (walletv1.StatementReply, error) {
	return walletv1.StatementReply{Entries: []walletv1.StatementEntry{{Seq: 9, Reason: "deposit", Amount: ton(5_000_000_000), BalanceAfter: ton(5_000_000_000), At: time.Now()}}}, nil
}

func wdHarness(t *testing.T) (*harness, *walletFake) {
	h, fc, _ := consoleHarness(t)
	wf := newWalletFake(fc)
	h.h.cfg.Console = wf
	return h, wf
}

func TestWithdrawalRoutesAreOperatorOnly(t *testing.T) {
	h, wf := wdHarness(t)
	customer, anon := h.login(100), (*http.Cookie)(nil)
	routes := []struct{ m, p, body string }{
		{"GET", "/api/admin/withdrawals?status=pending", ""},
		{"GET", "/api/admin/withdrawals/totals", ""},
		{"GET", "/api/admin/withdrawals/counts", ""},
		{"POST", "/api/admin/withdrawals/1/claim", "{}"},
		{"POST", "/api/admin/withdrawals/1/decide", `{"decision":"reject","reason":"x"}`},
		{"GET", "/api/admin/users/501/statement", ""},
	}
	for _, r := range routes {
		if w := h.do(r.m, r.p, customer, origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("customer %s %s: %d", r.m, r.p, w.Code)
		}
		if w := h.do(r.m, r.p, anon, origin, r.body); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s: %d", r.m, r.p, w.Code)
		}
	}
	if len(wf.calls) != 0 || wf.rows[1].Status != walletv1.WithdrawPending {
		t.Fatalf("a refused caller reached the wallet: %v", wf.calls)
	}
	// a write from another origin is refused even for the operator
	if w := h.do("POST", "/api/admin/withdrawals/1/claim", h.login(900), map[string]string{"Origin": "https://evil.example"}, "{}"); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin claim: %d", w.Code)
	}
}

func TestClaimNamesTheOperatorFromTheSessionAndReplays(t *testing.T) {
	h, wf := wdHarness(t)
	a := h.login(900)
	// a hostile body cannot choose the name or the key
	body := `{"claimed_by":"user:1","idempotency_key":"mine","decided_by":"user:1"}`
	for i := 0; i < 2; i++ {
		w := h.do("POST", "/api/admin/withdrawals/1/claim", a, origin, body)
		expect(t, w, 200)
		var rep walletv1.WithdrawReply
		if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		if rep.Withdrawal.Status != walletv1.WithdrawProcessing || rep.Withdrawal.ClaimedBy != "user:900" || rep.Replayed != (i == 1) {
			t.Fatalf("round %d: %+v", i, rep)
		}
	}
	want := "claim|panel:wd:claim:1:900|user:900"
	if len(wf.calls) != 2 || wf.calls[0] != want || wf.calls[1] != want {
		t.Fatalf("calls %v", wf.calls)
	}
	// another operator on the same row conflicts and the message names who
	h.h.cfg.Admins = append(h.h.cfg.Admins, 901)
	w := h.do("POST", "/api/admin/withdrawals/1/claim", h.login(901), origin, "{}")
	expect(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), `"reason":"already_decided"`) || !strings.Contains(w.Body.String(), "user:900") {
		t.Fatal(w.Body.String())
	}
}

func TestHashCannotBeRecordedBeforeAClaim(t *testing.T) {
	h, wf := wdHarness(t)
	a := h.login(900)
	ok := `{"decision":"approve","tx_hash":"` + strings.Repeat("ab", 32) + `"}`
	w := h.do("POST", "/api/admin/withdrawals/2/decide", a, origin, ok)
	expect(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), `"reason":"not_claimed"`) || wf.rows[2].Status != walletv1.WithdrawPending {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", "/api/admin/withdrawals/2/claim", a, origin, "{}"), 200)
	w = h.do("POST", "/api/admin/withdrawals/2/decide", a, origin, ok)
	expect(t, w, 200)
	// a retry replays, with the same stable key
	expect(t, h.do("POST", "/api/admin/withdrawals/2/decide", a, origin, ok), 200)
	last := wf.calls[len(wf.calls)-1]
	if last != "approve|panel:wd:approve:2:900|user:900" {
		t.Fatal(last)
	}
}

func TestDecideFieldErrors(t *testing.T) {
	h, wf := wdHarness(t)
	a := h.login(900)
	for _, id := range []string{"1", "3"} {
		expect(t, h.do("POST", "/api/admin/withdrawals/"+id+"/claim", a, origin, "{}"), 200)
	}
	good := strings.Repeat("cd", 32)
	expect(t, h.do("POST", "/api/admin/withdrawals/1/decide", a, origin, `{"decision":"approve","tx_hash":"`+good+`"}`), 200)

	n := len(wf.calls)
	for _, bad := range []string{"", "has space", "bad!", strings.Repeat("a", 129)} {
		w := h.do("POST", "/api/admin/withdrawals/3/decide", a, origin, `{"decision":"approve","tx_hash":"`+bad+`"}`)
		expect(t, w, 400)
		if !strings.Contains(w.Body.String(), `"reason":"bad_tx_hash"`) {
			t.Fatal(w.Body.String())
		}
	}
	if len(wf.calls) != n {
		t.Fatal("a malformed hash reached the wallet")
	}
	// the wallet's own refusal comes through with its reason
	w := h.do("POST", "/api/admin/withdrawals/3/decide", a, origin, `{"decision":"approve","tx_hash":"`+good+`"}`)
	expect(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), `"reason":"duplicate_tx_hash"`) {
		t.Fatal(w.Body.String())
	}
	// reject needs a reason; unknown decisions are refused
	expect(t, h.do("POST", "/api/admin/withdrawals/3/decide", a, origin, `{"decision":"reject","reason":"  "}`), 400)
	expect(t, h.do("POST", "/api/admin/withdrawals/3/decide", a, origin, `{"decision":"maybe"}`), 400)
	// already decided: names who
	w = h.do("POST", "/api/admin/withdrawals/1/decide", a, origin, `{"decision":"reject","reason":"late"}`)
	expect(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), `"reason":"already_decided"`) || !strings.Contains(w.Body.String(), "user:900") {
		t.Fatal(w.Body.String())
	}
}

func TestWithdrawalListCountsAndStatement(t *testing.T) {
	h, _ := wdHarness(t)
	a := h.login(900)
	expect(t, h.do("POST", "/api/admin/withdrawals/1/claim", a, origin, "{}"), 200)
	w := h.do("GET", "/api/admin/withdrawals/counts", a, nil, "")
	expect(t, w, 200)
	var c withdrawCounts
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	if c.Pending != 2 || c.Processing != 1 || c.Sent != 0 {
		t.Fatalf("%+v", c)
	}
	w = h.do("GET", "/api/admin/withdrawals?status=processing", a, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"claimed_by":"user:900"`) || !strings.Contains(w.Body.String(), `"minor":"1900000000"`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("GET", "/api/admin/withdrawals?status=bogus", a, nil, ""), 400)
	expect(t, h.do("GET", "/api/admin/users/501/statement", a, nil, ""), 200)
	expect(t, h.do("GET", "/api/admin/users/abc/statement", a, nil, ""), 400)
}

func TestWithdrawalsOffWithoutWalletConsole(t *testing.T) {
	h, _, _ := consoleHarness(t)
	expect(t, h.do("GET", "/api/admin/withdrawals", h.login(900), nil, ""), http.StatusNotImplemented)
}

func TestCustomerStatementIsTheSessionsOwn(t *testing.T) {
	h, wf := wdHarness(t)
	_ = wf
	expect(t, h.do("GET", "/api/wallet/statement", nil, nil, ""), http.StatusUnauthorized)
	w := h.do("GET", "/api/wallet/statement?limit=500", h.login(100), nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"reason":"deposit"`) {
		t.Fatalf("body: %s", w.Body.String())
	}
	// A plain customer has no way to name another user.
	expect(t, h.do("GET", "/api/wallet/statement?id=7", h.login(100), nil, ""), 200)
}
