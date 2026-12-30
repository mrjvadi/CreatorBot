package walletapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/auth"
	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/policy"
	"github.com/mrjvadi/wallet/internal/store"
)

// These run against a real Postgres, like the store's tests:
//
//	WALLET_TEST_DSN='postgres://test:test@127.0.0.1:55440/<db>?sslmode=disable' go test ./internal/walletapi/
//
// where <db> has migrations 0001..0005 applied.

const oneTON = 1_000_000_000

// A real, checksum-valid mainnet address (TON docs) and its non-bounceable form.
const (
	goodAddr = "EQCD39VS5jcptHL8vMjEXrzGaRcCVYto7HUn4bpAOg8xqB2N"
	uqAddr   = "UQCD39VS5jcptHL8vMjEXrzGaRcCVYto7HUn4bpAOg8xqEBI"
)

type seqIDs struct{ n atomic.Int64 }

func (s *seqIDs) NewTxID() (ledger.TxID, error) {
	return ledger.TxID(fmt.Sprintf("00000000-0000-4000-8000-%012d", s.n.Add(1))), nil
}

type fakeClock struct{ t atomic.Pointer[time.Time] }

func (c *fakeClock) Now() time.Time  { return *c.t.Load() }
func (c *fakeClock) Set(t time.Time) { c.t.Store(&t) }

type rig struct {
	t     *testing.T
	api   *API
	st    *store.Store
	pool  *pgxpool.Pool
	clock *fakeClock
	ctx   context.Context
	seq   int // ids of the movements a test posts itself
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dsn := os.Getenv("WALLET_TEST_DSN")
	if dsn == "" {
		t.Skip("WALLET_TEST_DSN is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx,
		`begin; set local session_replication_role = replica; -- refunds refuses truncate
		 truncate holds, entries, transactions, balances, accounts, withdrawals, p2p_daily_usage, user_notices restart identity cascade;
		 commit`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `update assets set enabled = (asset = 'TON'), withdrawable = (asset = 'TON')`); err != nil {
		t.Fatal(err)
	}
	st, err := store.FromPool(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []ledger.Account{
		{ID: "chain:ton", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeExternal, AllowNegative: true},
		{ID: "system:revenue:TON", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeSystem},
		{ID: "system:treasury:TON", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeSystem, AllowNegative: true},
	} {
		if err := st.OpenAccount(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	clock := &fakeClock{}
	clock.Set(time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC))
	api := New(st, nil, allowAll{}, &seqIDs{}, clock)
	return &rig{t: t, api: api, st: st, pool: pool, clock: clock, ctx: ctx}
}

// user opens a user's accounts (as a first deposit would) and funds TON.
func (r *rig) user(id int64, tonBalance int64) {
	r.t.Helper()
	p := walletv1.Party{Kind: "user", ID: fmt.Sprint(id)}
	if err := r.api.ensureAccounts(r.ctx, p, true); err != nil {
		r.t.Fatal(err)
	}
	if tonBalance > 0 {
		amt := money.MustPositive(money.AssetTON, tonBalance)
		neg, _ := amt.Neg()
		if _, err := r.st.Post(r.ctx, ledger.Transaction{
			ID: ledger.TxID(fmt.Sprintf("00000000-0000-4000-9000-%012d", id)), IdempotencyKey: fmt.Sprint("fund", id),
			Reason: "deposit", CreatedAt: r.clock.Now(),
			Entries: []ledger.Entry{{Account: "chain:ton", Amount: neg}, {Account: AccountFor(p, money.AssetTON), Amount: amt.Amount()}},
		}); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *rig) bal(account string) int64 {
	r.t.Helper()
	b, err := r.st.Balance(r.ctx, ledger.AccountID(account))
	if err != nil {
		r.t.Fatal(err)
	}
	return b.Minor()
}

func (r *rig) books() {
	r.t.Helper()
	if drift, err := r.st.Audit(r.ctx); err != nil || len(drift) != 0 {
		r.t.Fatalf("drift %+v %v", drift, err)
	}
	totals, _ := r.st.TotalByAsset(r.ctx)
	for a, v := range totals {
		if v != 0 {
			r.t.Fatalf("%s totals %d", a, v)
		}
	}
	if m, err := r.st.AuditHolds(r.ctx); err != nil || len(m) != 0 {
		r.t.Fatalf("holds %+v %v", m, err)
	}
	if m, err := r.st.AuditWithdrawals(r.ctx); err != nil || len(m) != 0 {
		r.t.Fatalf("withdrawals %+v %v", m, err)
	}
}

func bot() walletv1.Caller   { return caller(ServiceWalletBot) }
func panel() walletv1.Caller { return caller("panel") }

func ton(v int64) moneyv1.Positive { return moneyv1.MustPositive(moneyv1.AssetTON, v) }

func (r *rig) p2p(key string, from, to, minor int64) (walletv1.P2PReply, error) {
	return r.api.P2P(r.ctx, walletv1.P2PRequest{Caller: bot(), IdempotencyKey: key,
		FromTelegramID: from, ToTelegramID: to, Asset: moneyv1.AssetTON, Amount: ton(minor)})
}

func reasonOf(t *testing.T, err error, code, reason string) {
	t.Helper()
	var f Fault
	if !errors.As(err, &f) || f.Code != code || f.Reason != reason {
		t.Fatalf("got %v, want %s / %s", err, code, reason)
	}
}

// ── the bot may not use the general money subjects ────────────────────────

func TestWalletbotIsRefusedOnEveryGeneralMoneySubject(t *testing.T) {
	// Two configurations: the built-in policy, and one that (by mistake) lists
	// walletbot for everything. The wallet refuses the bot in both.
	permissive, err := auth.ParseDebitPolicy("walletbot=user:*,system:*,external:ton;creatorbot=user:*;adsbot=user:*")
	if err != nil {
		t.Fatal(err)
	}
	for name, policy := range map[string]DebitPolicy{"default policy": auth.DefaultDebitPolicy(), "a policy listing the bot": permissive} {
		t.Run(name, func(t *testing.T) {
			// No store, no payer: the refusal happens before either is reached.
			api := New(nil, nil, allowAll{}, nil, nil).WithDebitPolicy(policy)
			ctx := context.Background()
			user := walletv1.Party{Kind: "user", ID: "1"}
			treasury := walletv1.Party{Kind: "system", ID: "treasury"}
			for _, svc := range []string{ServiceWalletBot, "creatorbot", "adsbot"} {
				c := caller(svc)
				_, e1 := api.Transfer(ctx, walletv1.TransferRequest{Caller: c, IdempotencyKey: "k", From: user, To: treasury, Amount: one(), Reason: "x"})
				_, e2 := api.Pay(ctx, walletv1.PayRequest{Caller: c, IdempotencyKey: "k", Payer: user, Payee: treasury, Price: one(), Reason: "x"})
				_, e3 := api.Hold(ctx, walletv1.HoldRequest{Caller: c, IdempotencyKey: "k", HoldID: "h", Party: user, Amount: one(), Reason: "x"})
				_, e4 := api.Capture(ctx, walletv1.CaptureRequest{Caller: c, IdempotencyKey: "k", HoldID: "h", Destination: treasury, Amount: one()})
				_, e5 := api.Release(ctx, walletv1.ReleaseRequest{Caller: c, IdempotencyKey: "k", HoldID: "h"})
				for subj, err := range map[string]error{
					walletv1.SubjTransfer: e1, walletv1.SubjPay: e2, walletv1.SubjHold: e3,
					walletv1.SubjCapture: e4, walletv1.SubjRelease: e5,
				} {
					var f Fault
					if !errors.As(err, &f) || f.Code != CodePermissionDenied || f.Reason != ReasonServiceNotAllowed {
						t.Errorf("%s on %s: got %v, want permission_denied / service_not_allowed", svc, subj, err)
					}
				}
			}
		})
	}
}

func TestWalletbotIsNotInTheDefaultDebitPolicy(t *testing.T) {
	p := auth.DefaultDebitPolicy()
	for _, kind := range [][2]string{{"user", "1"}, {"system", "treasury"}, {"system", "revenue"}, {"external", "ton"}} {
		if p.MayDebit(ServiceWalletBot, kind[0], kind[1]) {
			t.Errorf("the default policy lets walletbot debit %s:%s", kind[0], kind[1])
		}
	}
}

func TestNoCallerCanNameTheHoldsWalletdOwns(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	w, err := r.api.WithdrawRequest(r.ctx, walletv1.WithdrawRequest{Caller: bot(), IdempotencyKey: "w1", TelegramID: 1,
		Amount: ton(2 * oneTON), Address: goodAddr})
	if err != nil {
		t.Fatal(err)
	}
	// "walletd" + "withdraw:<id>" and "walletd:withdraw" + "<id>" both scope to
	// the internal hold id. Both are refused before they can reach it.
	for _, tc := range []struct{ svc, hold string }{
		{"walletd", fmt.Sprintf("withdraw:%d", w.Withdrawal.ID)},
		{"walletd:withdraw", fmt.Sprint(w.Withdrawal.ID)},
	} {
		_, err := r.api.Capture(r.ctx, walletv1.CaptureRequest{Caller: caller(tc.svc), IdempotencyKey: "steal", HoldID: tc.hold,
			Destination: walletv1.Party{Kind: "user", ID: "666"}, Amount: ton(2 * oneTON)})
		if err == nil {
			t.Fatalf("%s/%s captured a withdrawal hold", tc.svc, tc.hold)
		}
		_, err = r.api.Release(r.ctx, walletv1.ReleaseRequest{Caller: caller(tc.svc), IdempotencyKey: "steal2", HoldID: tc.hold})
		if err == nil {
			t.Fatalf("%s/%s released a withdrawal hold", tc.svc, tc.hold)
		}
	}
	if r.bal("hold:1:TON") != 2*oneTON {
		t.Fatal("the withdrawal's money was disturbed")
	}
	// An ordinary service with the same hold id reaches only its own namespace.
	_, err = r.api.Release(r.ctx, walletv1.ReleaseRequest{Caller: caller("creator"), IdempotencyKey: "x", HoldID: fmt.Sprintf("withdraw:%d", w.Withdrawal.ID)})
	reasonOf(t, err, CodeNotFound, walletv1.ReasonHoldNotFound)
	r.books()
}

// ── chain:ton is a source for everyone, a destination for the withdrawal only ──

func TestChainTonIsRefusedAsADestinationToEveryCaller(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	chain := walletv1.Party{Kind: "external", ID: "ton"}
	user := walletv1.Party{Kind: "user", ID: "1"}
	for _, svc := range []string{"creator", "ads", "panel", "revenue", ServiceWalletBot} {
		c := caller(svc)
		_, e1 := r.api.Transfer(r.ctx, walletv1.TransferRequest{Caller: c, IdempotencyKey: "k1" + svc, From: user, To: chain, Amount: one(), Reason: "x"})
		_, e2 := r.api.Pay(r.ctx, walletv1.PayRequest{Caller: c, IdempotencyKey: "k2" + svc, Payer: user, Payee: chain, Price: one(), Reason: "x"})
		_, e3 := r.api.Hold(r.ctx, walletv1.HoldRequest{Caller: c, IdempotencyKey: "k3" + svc, HoldID: "h", Party: chain, Amount: one(), Reason: "x"})
		_, e4 := r.api.Capture(r.ctx, walletv1.CaptureRequest{Caller: c, IdempotencyKey: "k4" + svc, HoldID: "h", Destination: chain, Amount: one()})
		for i, err := range []error{e1, e2, e3, e4} {
			if err == nil {
				t.Errorf("%s: call %d reached chain:ton", svc, i)
			}
		}
	}
	if r.bal("user:1:TON") != 10*oneTON || r.bal("chain:ton") != -10*oneTON {
		t.Fatal("money moved")
	}
	// Even a caller that gets past the API (a script, a new service) is stopped
	// by the database: no posting reaches an external account without a sent
	// withdrawal behind it.
	_, err := r.st.Post(r.ctx, ledger.Transaction{
		ID: "00000000-0000-4000-a000-000000000001", IdempotencyKey: "raw", Reason: "withdraw.sent", CreatedAt: r.clock.Now(),
		Entries: []ledger.Entry{
			{Account: "user:1:TON", Amount: money.MustNew(money.AssetTON, -oneTON)},
			{Account: "chain:ton", Amount: money.MustNew(money.AssetTON, oneTON)},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "sent withdrawal") {
		t.Fatalf("a raw posting to chain:ton: %v", err)
	}

	// The withdrawal path IS allowed to, once approved.
	w, err := r.api.WithdrawRequest(r.ctx, walletv1.WithdrawRequest{Caller: bot(), IdempotencyKey: "w1", TelegramID: 1, Amount: ton(2 * oneTON), Address: goodAddr})
	if err != nil {
		t.Fatal(err)
	}
	r.mustClaim(w.Withdrawal.ID)
	if _, err := r.api.AdminWithdrawDecide(r.ctx, walletv1.AdminWithdrawDecideRequest{Caller: panel(), IdempotencyKey: "d1",
		ID: w.Withdrawal.ID, Decision: walletv1.DecisionApprove, TxHash: "ab12", DecidedBy: "op"}); err != nil {
		t.Fatal(err)
	}
	if got, want := r.bal("chain:ton"), int64(-10*oneTON+2*oneTON-oneTON/20); got != want {
		t.Fatalf("chain:ton = %d, want %d", got, want)
	}
	r.books()
}

// ── P2P ────────────────────────────────────────────────────────────────────

func TestP2PMovesTONBetweenTwoExistingWallets(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	r.user(2, 0)
	got, err := r.p2p("p1", 1, 2, oneTON)
	if err != nil || got.Replayed || got.DailyRemaining.Minor() != 4*oneTON || got.TransactionID == "" {
		t.Fatalf("%+v %v", got, err)
	}
	if r.bal("user:1:TON") != 9*oneTON || r.bal("user:2:TON") != oneTON {
		t.Fatal("balances")
	}
	// A replay returns the same transaction and consumes nothing.
	again, err := r.p2p("p1", 1, 2, oneTON)
	if err != nil || !again.Replayed || again.TransactionID != got.TransactionID || again.DailyRemaining.Minor() != 4*oneTON {
		t.Fatalf("%+v %v", again, err)
	}
	if r.bal("user:1:TON") != 9*oneTON {
		t.Fatal("a replay moved money")
	}
	r.books()
}

func TestP2PRefusals(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	r.user(2, 0)

	_, err := r.p2p("a", 1, 1, oneTON)
	reasonOf(t, err, CodeInvalidArgument, walletv1.ReasonSelfTransfer)

	_, err = r.p2p("b", 1, 2, 2*oneTON+1)
	reasonOf(t, err, CodeInvalidArgument, walletv1.ReasonP2POverLimit)

	// A mistyped recipient: no wallet, and none is opened for it.
	_, err = r.p2p("c", 1, 99999, oneTON)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonRecipientUnknown)
	if _, err := r.st.Account(r.ctx, "user:99999:TON"); !errors.Is(err, store.ErrAccountNotFound) {
		t.Fatalf("a wallet was opened for the mistyped recipient: %v", err)
	}

	// CREDIT never moves between users here.
	_, err = r.api.P2P(r.ctx, walletv1.P2PRequest{Caller: bot(), IdempotencyKey: "d", FromTelegramID: 1, ToTelegramID: 2,
		Asset: moneyv1.AssetCredit, Amount: moneyv1.MustPositive(moneyv1.AssetCredit, oneTON)})
	reasonOf(t, err, CodeInvalidArgument, walletv1.ReasonUnsupportedAsset)

	// More than the balance.
	r.user(3, oneTON)
	_, err = r.p2p("e", 3, 2, 2*oneTON)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonInsufficientFunds)

	// A sender with no wallet at all.
	_, err = r.p2p("f", 77, 2, oneTON)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonInsufficientFunds)
	if _, err := r.st.Account(r.ctx, "user:77:TON"); !errors.Is(err, store.ErrAccountNotFound) {
		t.Fatal("a wallet was opened for the unknown sender")
	}

	// Same key, different amount.
	if _, err := r.p2p("g", 1, 2, oneTON); err != nil {
		t.Fatal(err)
	}
	_, err = r.p2p("g", 1, 2, 2*oneTON)
	reasonOf(t, err, CodeConflict, walletv1.ReasonKeyReused)

	// Nothing but the one good transfer moved money.
	if r.bal("user:1:TON") != 9*oneTON || r.bal("user:2:TON") != oneTON || r.bal("user:3:TON") != oneTON {
		t.Fatal("a refused transfer moved money")
	}
	r.books()
}

func TestOnlyWalletbotMayP2P(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	r.user(2, 0)
	for _, svc := range []string{"creator", "ads", "panel", "creatorbot", "adsbot", "bot_5", "walletbot2"} {
		_, err := r.api.P2P(r.ctx, walletv1.P2PRequest{Caller: caller(svc), IdempotencyKey: "k", FromTelegramID: 1, ToTelegramID: 2,
			Asset: moneyv1.AssetTON, Amount: ton(oneTON)})
		reasonOf(t, err, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
	}
	if r.bal("user:1:TON") != 10*oneTON {
		t.Fatal("money moved")
	}
}

func TestTheDailyCapHoldsAcrossTransfersAndRollsOverAtMidnightUTC(t *testing.T) {
	r := newRig(t)
	r.user(1, 50*oneTON)
	r.user(2, 0)
	r.clock.Set(time.Date(2026, 11, 6, 23, 59, 0, 0, time.UTC))
	for i, amt := range []int64{2 * oneTON, 2 * oneTON, oneTON} { // exactly the 5 TON cap
		if _, err := r.p2p(fmt.Sprint("c", i), 1, 2, amt); err != nil {
			t.Fatalf("transfer %d: %v", i, err)
		}
	}
	_, err := r.p2p("over", 1, 2, 1)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonDailyCapExceeded)
	if r.bal("user:2:TON") != 5*oneTON {
		t.Fatalf("recipient has %d", r.bal("user:2:TON"))
	}

	// Another sender has their own allowance.
	r.user(3, 5*oneTON)
	if _, err := r.p2p("other", 3, 2, 2*oneTON); err != nil {
		t.Fatal(err)
	}

	// A replay of a transfer made before midnight, after midnight, consumes nothing.
	r.clock.Set(time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC))
	rep, err := r.p2p("c0", 1, 2, 2*oneTON)
	if err != nil || !rep.Replayed || rep.DailyRemaining.Minor() != 5*oneTON {
		t.Fatalf("%+v %v", rep, err)
	}
	// And the new day starts with a full allowance.
	got, err := r.p2p("new-day", 1, 2, 2*oneTON)
	if err != nil || got.DailyRemaining.Minor() != 3*oneTON {
		t.Fatalf("%+v %v", got, err)
	}
	r.books()
}

// ── statement ──────────────────────────────────────────────────────────────

func TestAStatementShowsOnlyTheUsersOwnEntries(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	r.user(2, 0)
	if _, err := r.p2p("p1", 1, 2, oneTON); err != nil {
		t.Fatal(err)
	}
	if _, err := r.p2p("p2", 1, 2, oneTON); err != nil {
		t.Fatal(err)
	}
	page, err := r.api.Statement(r.ctx, walletv1.StatementRequest{Caller: bot(), TelegramID: 1, Limit: 2})
	if err != nil || len(page.Entries) != 2 || page.NextBefore == 0 {
		t.Fatalf("%+v %v", page, err)
	}
	if e := page.Entries[0]; e.Reason != "p2p" || e.Amount.Minor() != -oneTON || e.Counterparty != "user:2:TON" || e.BalanceAfter.Minor() != 8*oneTON {
		t.Fatalf("%+v", e)
	}
	rest, err := r.api.Statement(r.ctx, walletv1.StatementRequest{Caller: panel(), TelegramID: 1, Before: page.NextBefore})
	if err != nil || len(rest.Entries) != 1 || rest.Entries[0].Reason != "deposit" || rest.NextBefore != 0 {
		t.Fatalf("%+v %v", rest, err)
	}
	// User 2's statement has the incoming side only.
	two, err := r.api.Statement(r.ctx, walletv1.StatementRequest{Caller: bot(), TelegramID: 2})
	if err != nil || len(two.Entries) != 2 || two.Entries[0].Amount.Minor() != oneTON {
		t.Fatalf("%+v %v", two, err)
	}
	// A service that is not a reader is refused.
	_, err = r.api.Statement(r.ctx, walletv1.StatementRequest{Caller: caller("ads"), TelegramID: 1})
	reasonOf(t, err, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
}

// ── withdrawals through the API ────────────────────────────────────────────

func (r *rig) withdraw(key string, user, minor int64, addr string) (walletv1.WithdrawReply, error) {
	return r.api.WithdrawRequest(r.ctx, walletv1.WithdrawRequest{Caller: bot(), IdempotencyKey: key, TelegramID: user,
		Amount: ton(minor), Address: addr})
}

func (r *rig) claim(id int64) (walletv1.WithdrawReply, error) {
	return r.api.AdminWithdrawClaim(r.ctx, walletv1.AdminWithdrawClaimRequest{Caller: panel(),
		IdempotencyKey: fmt.Sprint("claim", id), ID: id, ClaimedBy: "operator"})
}

func (r *rig) mustClaim(id int64) {
	r.t.Helper()
	if got, err := r.claim(id); err != nil || got.Withdrawal.Status != walletv1.WithdrawProcessing {
		r.t.Fatalf("claim: %+v %v", got, err)
	}
}

func (r *rig) decide(id int64, d walletv1.AdminWithdrawDecideRequest) (walletv1.WithdrawReply, error) {
	d.Caller, d.ID = panel(), id
	if d.IdempotencyKey == "" {
		d.IdempotencyKey = fmt.Sprint("d", id, d.Decision)
	}
	if d.DecidedBy == "" {
		d.DecidedBy = "operator"
	}
	return r.api.AdminWithdrawDecide(r.ctx, d)
}

func TestWithdrawAddressValidationThroughTheAPI(t *testing.T) {
	r := newRig(t)
	r.user(1, 100*oneTON)
	r.api.limits.WithdrawMaxPending = 100

	flip := func(s string, i int) string {
		b := []byte(s)
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		return string(b)
	}
	for name, addr := range map[string]string{
		"corrupted in the middle": flip(goodAddr, 20),
		"corrupted checksum":      flip(goodAddr, 47),
		"too short":               goodAddr[:40],
		"raw form":                "0:83dfd552e63729b472fcbcc8c45ebcc6691702558b68ec7527e1ba403a0f31a8",
		"empty-ish":               "   ",
		"a url":                   "https://t.me/wallet",
	} {
		_, err := r.withdraw("k-"+name, 1, 2*oneTON, addr)
		var f Fault
		if err == nil || !errors.As(err, &f) || (f.Reason != walletv1.ReasonBadAddress && f.Code != CodeInvalidArgument) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if r.bal("hold:1:TON") != 0 || r.bal("user:1:TON") != 100*oneTON {
		t.Fatal("a refused address held money")
	}
	// Both forms of a good address are accepted; surrounding space is trimmed.
	for i, addr := range []string{goodAddr, uqAddr, "  " + goodAddr + "\n"} {
		w, err := r.withdraw(fmt.Sprint("good", i), 1, 2*oneTON, addr)
		if err != nil || strings.ContainsAny(w.Withdrawal.Address, " \n") {
			t.Fatalf("%q: %+v %v", addr, w, err)
		}
	}
	r.books()
}

func TestWithdrawRequestRefusals(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)

	// Below the minimum.
	_, err := r.withdraw("a", 1, oneTON-1, goodAddr)
	reasonOf(t, err, CodeInvalidArgument, walletv1.ReasonWithdrawBelowMin)

	// CREDIT can never leave.
	_, err = r.api.WithdrawRequest(r.ctx, walletv1.WithdrawRequest{Caller: bot(), IdempotencyKey: "b", TelegramID: 1,
		Amount: moneyv1.MustPositive(moneyv1.AssetCredit, 5*oneTON), Address: goodAddr})
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonNotWithdrawable)

	// Memo problems.
	for name, memo := range map[string]string{"too long": strings.Repeat("m", 121), "newline": "a\nb", "bad utf8": "a\xffb"} {
		_, err = r.api.WithdrawRequest(r.ctx, walletv1.WithdrawRequest{Caller: bot(), IdempotencyKey: "m" + name, TelegramID: 1,
			Amount: ton(2 * oneTON), Address: goodAddr, Memo: memo})
		if err == nil {
			t.Errorf("memo %s accepted", name)
		}
	}

	// More than the balance, and a user with no wallet.
	_, err = r.withdraw("c", 1, 11*oneTON, goodAddr)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonInsufficientFunds)
	_, err = r.withdraw("d", 424242, 2*oneTON, goodAddr)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonInsufficientFunds)

	// Only walletbot files requests.
	for _, svc := range []string{"panel", "creator", "creatorbot"} {
		_, err = r.api.WithdrawRequest(r.ctx, walletv1.WithdrawRequest{Caller: caller(svc), IdempotencyKey: "z", TelegramID: 1,
			Amount: ton(2 * oneTON), Address: goodAddr})
		reasonOf(t, err, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
	}

	// Nothing was held by any refused request, and no row exists.
	var n int
	if err := r.pool.QueryRow(r.ctx, `select count(*) from withdrawals`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows (%v)", n, err)
	}
	if r.bal("user:1:TON") != 10*oneTON {
		t.Fatal("balance changed")
	}

	// A good one, then the pending limit.
	w, err := r.api.WithdrawRequest(r.ctx, walletv1.WithdrawRequest{Caller: bot(), IdempotencyKey: "ok", TelegramID: 1,
		Amount: ton(2 * oneTON), Address: goodAddr, Memo: "для друга"})
	if err != nil {
		t.Fatal(err)
	}
	wd := w.Withdrawal
	if wd.Status != walletv1.WithdrawPending || wd.Amount.Minor() != 2*oneTON || wd.Fee.Minor() != oneTON/20 ||
		wd.Payout.Minor() != 2*oneTON-oneTON/20 || wd.Memo != "для друга" {
		t.Fatalf("%+v", wd)
	}
	_, err = r.withdraw("second", 1, 2*oneTON, goodAddr)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonWithdrawPendingLimit)
	r.books()
}

func TestWithdrawLifecycleThroughTheAPI(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	w, err := r.withdraw("w1", 1, 4*oneTON, goodAddr)
	if err != nil {
		t.Fatal(err)
	}
	id := w.Withdrawal.ID

	// The user's own list.
	list, err := r.api.Withdrawals(r.ctx, walletv1.WithdrawalsRequest{Caller: bot(), TelegramID: 1})
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != id {
		t.Fatalf("%+v %v", list, err)
	}
	if other, _ := r.api.Withdrawals(r.ctx, walletv1.WithdrawalsRequest{Caller: bot(), TelegramID: 2}); len(other.Items) != 0 {
		t.Fatal("another user's list shows this request")
	}

	// The operator's queue and totals.
	adm, err := r.api.AdminWithdrawals(r.ctx, walletv1.AdminWithdrawalsRequest{Caller: panel(), Status: walletv1.WithdrawPending})
	if err != nil || len(adm.Items) != 1 {
		t.Fatalf("%+v %v", adm, err)
	}
	tot, err := r.api.AdminWithdrawTotals(r.ctx, walletv1.AdminWithdrawTotalsRequest{Caller: caller("creator")})
	if err != nil || tot.PendingCount != 1 || tot.PendingPayout.Minor() != 4*oneTON-oneTON/20 || tot.SentCount != 0 {
		t.Fatalf("%+v %v", tot, err)
	}

	// Approving before anyone claimed it is refused, and decides nothing.
	_, err = r.decide(id, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionApprove, TxHash: "abc"})
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonNotClaimed)

	// "Start payout": claim, then send, then record the hash.
	cl, err := r.claim(id)
	if err != nil || cl.Replayed || cl.Withdrawal.Status != walletv1.WithdrawProcessing || cl.Withdrawal.ClaimedBy != "operator" || cl.Withdrawal.ClaimedAt == nil {
		t.Fatalf("%+v %v", cl, err)
	}
	if rep, err := r.claim(id); err != nil || !rep.Replayed {
		t.Fatalf("replayed claim: %+v %v", rep, err)
	}
	_, err = r.api.AdminWithdrawClaim(r.ctx, walletv1.AdminWithdrawClaimRequest{Caller: panel(), IdempotencyKey: "other", ID: id, ClaimedBy: "second operator"})
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonAlreadyDecided)
	// The user can no longer cancel; the money stays held.
	_, err = r.api.WithdrawCancel(r.ctx, walletv1.WithdrawCancelRequest{Caller: bot(), IdempotencyKey: "early", TelegramID: 1, ID: id})
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonNotCancellable)
	if r.bal("hold:1:TON") != 4*oneTON {
		t.Fatal("the hold moved on a claim")
	}
	// The claimed payout still counts as in flight for the reconciler.
	tot, err = r.api.AdminWithdrawTotals(r.ctx, walletv1.AdminWithdrawTotalsRequest{Caller: caller("creator")})
	if err != nil || tot.PendingCount != 1 || tot.PendingPayout.Minor() != 4*oneTON-oneTON/20 ||
		tot.ProcessingCount != 1 || tot.ProcessingPayout.Minor() != 4*oneTON-oneTON/20 {
		t.Fatalf("%+v %v", tot, err)
	}

	// A bad hash is refused and decides nothing.
	_, err = r.decide(id, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionApprove, TxHash: "has space"})
	reasonOf(t, err, CodeInvalidArgument, walletv1.ReasonBadTxHash)

	done, err := r.decide(id, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionApprove, TxHash: "AbC123+/=_-"})
	if err != nil || done.Withdrawal.Status != walletv1.WithdrawSent || done.Replayed || done.Withdrawal.TxHash != "AbC123+/=_-" {
		t.Fatalf("%+v %v", done, err)
	}
	// A retry with the same key answers; another approval is refused.
	if rep, err := r.decide(id, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionApprove, TxHash: "AbC123+/=_-"}); err != nil || !rep.Replayed {
		t.Fatalf("%+v %v", rep, err)
	}
	_, err = r.decide(id, walletv1.AdminWithdrawDecideRequest{IdempotencyKey: "another", Decision: walletv1.DecisionApprove, TxHash: "second"})
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonAlreadyDecided)
	_, err = r.decide(id, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionReject, Reason: "changed my mind"})
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonAlreadyDecided)
	// The user can no longer cancel.
	_, err = r.api.WithdrawCancel(r.ctx, walletv1.WithdrawCancelRequest{Caller: bot(), IdempotencyKey: "c", TelegramID: 1, ID: id})
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonNotCancellable)
	_, err = r.claim(id)
	if err != nil {
		// the same key as before: still the same claim, answered as a replay
		t.Fatalf("replayed claim after sent: %v", err)
	}

	tot, _ = r.api.AdminWithdrawTotals(r.ctx, walletv1.AdminWithdrawTotalsRequest{Caller: panel()})
	if tot.PendingCount != 0 || tot.SentCount != 1 || tot.SentPayout.Minor() != 4*oneTON-oneTON/20 {
		t.Fatalf("%+v", tot)
	}
	if r.bal("user:1:TON") != 6*oneTON || r.bal("hold:1:TON") != 0 || r.bal("system:revenue:TON") != oneTON/20 {
		t.Fatalf("user=%d hold=%d revenue=%d", r.bal("user:1:TON"), r.bal("hold:1:TON"), r.bal("system:revenue:TON"))
	}

	// The statement tells the story in plain reasons.
	st, err := r.api.Statement(r.ctx, walletv1.StatementRequest{Caller: bot(), TelegramID: 1})
	if err != nil || len(st.Entries) != 2 || st.Entries[0].Reason != "withdraw.hold" || st.Entries[0].Amount.Minor() != -4*oneTON {
		t.Fatalf("%+v %v", st, err)
	}
	r.books()
}

func TestCancelAndRejectGiveTheMoneyBack(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	r.api.limits.WithdrawMaxPending = 5
	a, _ := r.withdraw("a", 1, 3*oneTON, goodAddr)
	b, _ := r.withdraw("b", 1, 3*oneTON, goodAddr)
	if r.bal("user:1:TON") != 4*oneTON {
		t.Fatal("holds")
	}

	// Another user cannot cancel it; the owner can, twice.
	r.user(2, 0)
	_, err := r.api.WithdrawCancel(r.ctx, walletv1.WithdrawCancelRequest{Caller: bot(), IdempotencyKey: "x", TelegramID: 2, ID: a.Withdrawal.ID})
	reasonOf(t, err, CodeNotFound, walletv1.ReasonWithdrawalNotFound)
	c, err := r.api.WithdrawCancel(r.ctx, walletv1.WithdrawCancelRequest{Caller: bot(), IdempotencyKey: "c1", TelegramID: 1, ID: a.Withdrawal.ID})
	if err != nil || c.Withdrawal.Status != walletv1.WithdrawCancelled || c.Replayed {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = r.api.WithdrawCancel(r.ctx, walletv1.WithdrawCancelRequest{Caller: bot(), IdempotencyKey: "c2", TelegramID: 1, ID: a.Withdrawal.ID})
	if err != nil || !c.Replayed {
		t.Fatalf("%+v %v", c, err)
	}

	r.mustClaim(b.Withdrawal.ID) // reject works from processing too
	rej, err := r.decide(b.Withdrawal.ID, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionReject, Reason: "address belongs to an exchange"})
	if err != nil || rej.Withdrawal.Status != walletv1.WithdrawRejected || rej.Withdrawal.RejectReason != "address belongs to an exchange" {
		t.Fatalf("%+v %v", rej, err)
	}
	if r.bal("user:1:TON") != 10*oneTON || r.bal("hold:1:TON") != 0 || r.bal("chain:ton") != -10*oneTON {
		t.Fatal("not given back")
	}
	// The user sees the reason.
	list, _ := r.api.Withdrawals(r.ctx, walletv1.WithdrawalsRequest{Caller: bot(), TelegramID: 1})
	if len(list.Items) != 2 || list.Items[0].RejectReason == "" {
		t.Fatalf("%+v", list)
	}
	r.books()
}

// ── the admin surface is the panel's alone ─────────────────────────────────

func TestNoBotRoleCanReachTheAdminSurface(t *testing.T) {
	r := newRig(t)
	r.user(1, 10*oneTON)
	w, _ := r.withdraw("w", 1, 2*oneTON, goodAddr)

	for _, svc := range []string{ServiceWalletBot, "creatorbot", "adsbot", "ads", "bot_9", "creator"} {
		c := caller(svc)
		_, e0 := r.api.AdminWithdrawClaim(r.ctx, walletv1.AdminWithdrawClaimRequest{Caller: c, IdempotencyKey: "k", ID: w.Withdrawal.ID, ClaimedBy: "me"})
		reasonOf(t, e0, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
		_, e1 := r.api.AdminWithdrawals(r.ctx, walletv1.AdminWithdrawalsRequest{Caller: c})
		_, e2 := r.api.AdminWithdrawDecide(r.ctx, walletv1.AdminWithdrawDecideRequest{Caller: c, IdempotencyKey: "k", ID: w.Withdrawal.ID,
			Decision: walletv1.DecisionApprove, TxHash: "abc", DecidedBy: "me"})
		reasonOf(t, e1, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
		reasonOf(t, e2, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
	}
	// creator may read the totals (its reconciler needs them) but nothing else.
	if _, err := r.api.AdminWithdrawTotals(r.ctx, walletv1.AdminWithdrawTotalsRequest{Caller: caller("creator")}); err != nil {
		t.Fatal(err)
	}
	for _, svc := range []string{ServiceWalletBot, "creatorbot", "adsbot", "ads"} {
		_, err := r.api.AdminWithdrawTotals(r.ctx, walletv1.AdminWithdrawTotalsRequest{Caller: caller(svc)})
		reasonOf(t, err, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
	}
	got, _, _ := r.st.Withdrawals(r.ctx, store.WithdrawalFilter{})
	if got[0].Status != store.WithdrawPending {
		t.Fatal("a refused caller decided a withdrawal")
	}
	r.books()
}

func TestLimitsAreValidated(t *testing.T) {
	good := DefaultLimits()
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Limits){
		"zero cap":                   func(l *Limits) { l.P2PDailyCap = 0 },
		"max transfer above the cap": func(l *Limits) { l.P2PMaxPerTransfer = l.P2PDailyCap + 1 },
		"negative fee":               func(l *Limits) { l.WithdrawFee = -1 },
		"min not above the fee":      func(l *Limits) { l.WithdrawMin = l.WithdrawFee },
		"no pending allowed":         func(l *Limits) { l.WithdrawMaxPending = 0 },
	} {
		l := good
		mutate(&l)
		if l.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if good.P2PDailyCap != 5*oneTON || good.P2PMaxPerTransfer != 2*oneTON || good.WithdrawMin != oneTON ||
		good.WithdrawFee != oneTON/20 || good.WithdrawMaxPending != 1 {
		t.Fatalf("the defaults are not the owner's: %+v", good)
	}
}

// ── limits ─────────────────────────────────────────────────────────────────

func TestLimitsReportWhatTheWalletEnforcesAndTheUsersRemainingAllowance(t *testing.T) {
	r := newRig(t)
	r.api.WithLimits(Limits{P2PDailyCap: 7 * oneTON, P2PMaxPerTransfer: 3 * oneTON, WithdrawMin: 2 * oneTON,
		WithdrawFee: oneTON / 10, WithdrawMaxPending: 2})
	r.user(1, 50*oneTON)
	r.user(2, 0)

	got, err := r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: bot()})
	if err != nil {
		t.Fatal(err)
	}
	if got.WithdrawMin.Minor() != 2*oneTON || got.WithdrawFee.Minor() != oneTON/10 || got.WithdrawMaxPending != 2 ||
		got.P2PMaxPerTransfer.Minor() != 3*oneTON || got.P2PDailyCap.Minor() != 7*oneTON || got.P2PDailyRemaining != nil {
		t.Fatalf("%+v", got)
	}
	if got.WithdrawMin.Asset() != moneyv1.AssetTON {
		t.Fatal("limits are TON")
	}

	// Remaining follows the transfers actually made today, per user.
	if _, err := r.p2p("a", 1, 2, 3*oneTON); err != nil {
		t.Fatal(err)
	}
	got, err = r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: bot(), TelegramID: 1})
	if err != nil || got.P2PDailyRemaining == nil || got.P2PDailyRemaining.Minor() != 4*oneTON {
		t.Fatalf("%+v %v", got, err)
	}
	other, err := r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: bot(), TelegramID: 2})
	if err != nil || other.P2PDailyRemaining == nil || other.P2PDailyRemaining.Minor() != 7*oneTON {
		t.Fatalf("%+v %v", other, err)
	}
	// It agrees with what the next transfer reports, and it reads without consuming.
	again, _ := r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: bot(), TelegramID: 1})
	if again.P2PDailyRemaining.Minor() != 4*oneTON {
		t.Fatal("reading limits consumed allowance")
	}
	p, err := r.p2p("b", 1, 2, oneTON)
	if err != nil || p.DailyRemaining.Minor() != 3*oneTON {
		t.Fatalf("%+v %v", p, err)
	}
	// A new day resets it.
	r.clock.Set(time.Date(2026, 11, 7, 0, 0, 1, 0, time.UTC))
	next, _ := r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: bot(), TelegramID: 1})
	if next.P2PDailyRemaining.Minor() != 7*oneTON {
		t.Fatalf("%+v", next)
	}
}

func TestLimitsAreForReadersOnly(t *testing.T) {
	r := newRig(t)
	for _, svc := range []string{"creator", "ads", "creatorbot", "adsbot", "bot_5"} {
		_, err := r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: caller(svc)})
		reasonOf(t, err, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
	}
	if _, err := r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: panel()}); err != nil {
		t.Fatalf("panel: %v", err)
	}
	_, err := r.api.Limits(r.ctx, walletv1.LimitsRequest{Caller: bot(), TelegramID: -1})
	if err == nil {
		t.Fatal("negative telegram id accepted")
	}
}

// ── notices (outbox) ───────────────────────────────────────────────────────

func (r *rig) claimNotices(limit int) []walletv1.Notice {
	r.t.Helper()
	got, err := r.api.NoticesClaim(r.ctx, walletv1.NoticesClaimRequest{Caller: bot(), Limit: limit})
	if err != nil {
		r.t.Fatal(err)
	}
	return got.Items
}

func TestADecisionReachesWalletbotAsANoticeAndAckSettlesIt(t *testing.T) {
	r := newRig(t)
	r.user(1, 20*oneTON)
	r.user(2, 20*oneTON)
	w1, err := r.withdraw("w1", 1, 3*oneTON, goodAddr)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := r.withdraw("w2", 2, 2*oneTON, goodAddr)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.claimNotices(10); len(got) != 0 {
		t.Fatalf("requests alone announced something: %+v", got)
	}
	r.mustClaim(w1.Withdrawal.ID)
	if _, err := r.decide(w1.Withdrawal.ID, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionApprove, TxHash: "feedbeef"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.decide(w2.Withdrawal.ID, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionReject, Reason: "bad <b>address</b>"}); err != nil {
		t.Fatal(err)
	}
	// the same decisions again (replays) add nothing
	_, _ = r.decide(w1.Withdrawal.ID, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionApprove, TxHash: "feedbeef"})
	_, _ = r.decide(w2.Withdrawal.ID, walletv1.AdminWithdrawDecideRequest{Decision: walletv1.DecisionReject, Reason: "bad <b>address</b>"})
	// a user's own cancel is not announced
	w3, _ := r.withdraw("w3", 1, 2*oneTON, goodAddr)
	if _, err := r.api.WithdrawCancel(r.ctx, walletv1.WithdrawCancelRequest{Caller: bot(), IdempotencyKey: "c3", TelegramID: 1, ID: w3.Withdrawal.ID}); err != nil {
		t.Fatal(err)
	}

	got := r.claimNotices(10)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	s, rj := got[0], got[1]
	if s.Kind != walletv1.NoticeWithdrawSent || s.TelegramID != 1 || s.Payload.WithdrawalID != w1.Withdrawal.ID ||
		s.Payload.Payout.Minor() != 3*oneTON-oneTON/20 || s.Payload.Amount.Minor() != 3*oneTON || s.Payload.Fee.Minor() != oneTON/20 ||
		s.Payload.TxHash != "feedbeef" || s.Attempts != 1 || s.Payload.Payout.Asset() != moneyv1.AssetTON {
		t.Fatalf("%+v", s)
	}
	if rj.Kind != walletv1.NoticeWithdrawRejected || rj.TelegramID != 2 || rj.Payload.Reason != "bad <b>address</b>" || rj.Payload.TxHash != "" {
		t.Fatalf("%+v", rj)
	}
	// leased: a second claim gets nothing until the lease runs out
	if again := r.claimNotices(10); len(again) != 0 {
		t.Fatalf("%+v", again)
	}
	ack, err := r.api.NoticesAck(r.ctx, walletv1.NoticeAckRequest{Caller: bot(), ID: s.ID, Outcome: walletv1.OutcomeDelivered})
	if err != nil || ack.State != "delivered" {
		t.Fatalf("%+v %v", ack, err)
	}
	if ack2, err := r.api.NoticesAck(r.ctx, walletv1.NoticeAckRequest{Caller: bot(), ID: s.ID, Outcome: walletv1.OutcomeDelivered}); err != nil || ack2.State != "delivered" {
		t.Fatalf("not idempotent: %+v %v", ack2, err)
	}
	// the other one is retried: released at once, and after the lease expires it is no different
	if a, _ := r.api.NoticesAck(r.ctx, walletv1.NoticeAckRequest{Caller: bot(), ID: rj.ID, Outcome: walletv1.OutcomeRetry}); a.State != walletv1.NoticeStateOpen {
		t.Fatalf("%+v", a)
	}
	again := r.claimNotices(10)
	if len(again) != 1 || again[0].ID != rj.ID || again[0].Attempts != 2 {
		t.Fatalf("%+v", again)
	}
	// crash without ack: after the lease the same notice comes round again
	r.clock.Set(r.clock.Now().Add(NoticeLease + time.Second))
	redo := r.claimNotices(10)
	if len(redo) != 1 || redo[0].ID != rj.ID || redo[0].Attempts != 3 {
		t.Fatalf("%+v", redo)
	}
	_, err = r.api.NoticesAck(r.ctx, walletv1.NoticeAckRequest{Caller: bot(), ID: 99999, Outcome: walletv1.OutcomeDelivered})
	reasonOf(t, err, CodeNotFound, walletv1.ReasonNoticeNotFound)
	r.books()
}

func TestNoticesAreForWalletbotOnly(t *testing.T) {
	r := newRig(t)
	for _, svc := range []string{"panel", "creator", "ads", "creatorbot", "adsbot", "bot_5", "walletbot2"} {
		_, err := r.api.NoticesClaim(r.ctx, walletv1.NoticesClaimRequest{Caller: caller(svc)})
		reasonOf(t, err, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
		_, err = r.api.NoticesAck(r.ctx, walletv1.NoticeAckRequest{Caller: caller(svc), ID: 1, Outcome: walletv1.OutcomeDelivered})
		reasonOf(t, err, CodePermissionDenied, walletv1.ReasonServiceNotAllowed)
	}
	if _, err := r.api.NoticesClaim(r.ctx, walletv1.NoticesClaimRequest{Caller: bot(), Limit: walletv1.NoticesMaxClaim + 1}); err == nil {
		t.Fatal("limit above the maximum accepted")
	}
	if _, err := r.api.NoticesAck(r.ctx, walletv1.NoticeAckRequest{Caller: bot(), ID: 1, Outcome: "whatever"}); err == nil {
		t.Fatal("bad outcome accepted")
	}
}

func TestManualCreditUsesTreasuryAndReplaysThroughLedger(t *testing.T) {
	r := newRig(t)
	payer, err := policy.NewPayer(r.st, r.st.Registry(), []money.Asset{money.AssetCredit, money.AssetTON})
	if err != nil {
		t.Fatal(err)
	}
	r.api.payer = payer
	req := walletv1.TransferRequest{
		Caller: caller("creator"), IdempotencyKey: "admin-credit:ledger-test",
		From:   walletv1.Party{Kind: "system", ID: "treasury"},
		To:     walletv1.Party{Kind: "user", ID: "77"},
		Amount: ton(oneTON), Reason: "manual_credit",
	}
	first, err := r.api.Transfer(r.ctx, req)
	if err != nil || first.Replayed {
		t.Fatalf("first transfer: %+v %v", first, err)
	}
	second, err := r.api.Transfer(r.ctx, req)
	if err != nil || !second.Replayed || second.TransactionID != first.TransactionID {
		t.Fatalf("replayed transfer: %+v %v", second, err)
	}
	if got := r.bal("user:77:TON"); got != oneTON {
		t.Fatalf("recipient balance = %d, want %d", got, oneTON)
	}
	if got := r.bal("system:treasury:TON"); got != -oneTON {
		t.Fatalf("treasury balance = %d, want %d", got, -oneTON)
	}
	if got := r.bal("chain:ton"); got != 0 {
		t.Fatalf("manual credit changed chain balance by %d", got)
	}
	r.books()
}

func TestWalletbotOpensZeroBalanceWalletWithoutDeposit(t *testing.T) {
	r := newRig(t)
	req := walletv1.BalanceRequest{
		Caller: walletv1.Caller{ServiceID: ServiceWalletBot, ServiceKey: "test"},
		Party:  userParty(902),
	}
	for i := 0; i < 2; i++ {
		if _, err := r.api.Open(r.ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	balance, err := r.st.Balance(r.ctx, AccountFor(req.Party, money.AssetTON))
	if err != nil || balance.Minor() != 0 {
		t.Fatalf("new wallet balance: %v, %v", balance, err)
	}
	r.user(901, oneTON)
	_, err = r.api.P2P(r.ctx, walletv1.P2PRequest{
		Caller: req.Caller, IdempotencyKey: "new-wallet-test", FromTelegramID: 901,
		ToTelegramID: 902, Asset: money.AssetTON, Amount: ton(oneTON),
	})
	if err != nil {
		t.Fatalf("transfer to a wallet opened with start: %v", err)
	}
}
