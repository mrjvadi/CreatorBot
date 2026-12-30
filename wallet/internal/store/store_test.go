package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/policy"
)

// These tests run against a real Postgres, because the invariants they check
// live partly in the schema — a fake would prove nothing about the thing that
// actually guards the money.
//
//	createdb wallet && psql -d wallet -f migrations/0001_ledger.sql
//	WALLET_TEST_DSN='postgres://.../wallet' go test ./internal/store/
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("WALLET_TEST_DSN")
	if dsn == "" {
		t.Skip("WALLET_TEST_DSN is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

const oneTON = 1_000_000_000

func ton(v int64) money.Positive { return money.MustPositive(money.AssetTON, v) }
func amt(v int64) money.Amount   { return money.MustNew(money.AssetTON, v) }

type fixture struct {
	store *Store
	ctx   context.Context
}

// newFixture truncates the ledger and opens the standard set of accounts.
func newFixture(t *testing.T, tonBalance int64) fixture {
	t.Helper()
	ctx := context.Background()
	pool := testPool(t)

	if _, err := pool.Exec(ctx,
		`begin; set local session_replication_role = replica; -- refunds refuses truncate
		 truncate holds, entries, transactions, balances, accounts, withdrawals, p2p_daily_usage, user_notices restart identity cascade;
		 commit`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	// Assets are configuration, not test data; put them back as the migration
	// left them in case an earlier test changed them.
	if _, err := pool.Exec(ctx,
		`update assets set enabled = (asset = 'TON'), withdrawable = (asset = 'TON')`); err != nil {
		t.Fatalf("reset assets: %v", err)
	}

	s, err := FromPool(ctx, pool)
	if err != nil {
		t.Fatalf("FromPool: %v", err)
	}

	for _, a := range []ledger.Account{
		{ID: "chain:ton", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeExternal, AllowNegative: true},
		{ID: "revenue:ton", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeSystem},
		{ID: "user:1:ton", Owner: "1", Asset: money.AssetTON, Type: ledger.TypeUser},
		{ID: "user:2:ton", Owner: "2", Asset: money.AssetTON, Type: ledger.TypeUser},
	} {
		if err := s.OpenAccount(ctx, a); err != nil {
			t.Fatalf("OpenAccount %s: %v", a.ID, err)
		}
	}

	f := fixture{store: s, ctx: ctx}
	if tonBalance > 0 {
		f.transfer(t, "tx_fund", "k_fund", "deposit", "chain:ton", "user:1:ton", tonBalance)
	}
	return f
}

func (f fixture) transfer(t *testing.T, id, key, reason string, from, to ledger.AccountID, minor int64) ledger.PostResult {
	t.Helper()
	res, err := f.post(id, key, reason, from, to, minor)
	if err != nil {
		t.Fatalf("transfer %s: %v", id, err)
	}
	return res
}

func (f fixture) post(id, key, reason string, from, to ledger.AccountID, minor int64) (ledger.PostResult, error) {
	amount := ton(minor)
	debit, err := amount.Neg()
	if err != nil {
		return ledger.PostResult{}, err
	}
	return f.store.Post(f.ctx, ledger.Transaction{
		ID:             ledger.TxID(uuidFor(id)),
		IdempotencyKey: key,
		Reason:         reason,
		CreatedAt:      time.Now().UTC(),
		Entries: []ledger.Entry{
			{Account: from, Amount: debit},
			{Account: to, Amount: amount.Amount()},
		},
	})
}

// uuidFor turns a readable test name into a stable uuid, so a failure names the
// transaction rather than a random string.
//
// It hashes rather than encoding the characters: an earlier version took the
// low nibble of each byte and padded to 32, which gave "tx_ab_1" and
// "tx_ab_10" the same id and made a primary-key collision look like a deadlock.
func uuidFor(name string) string {
	sum := sha256.Sum256([]byte(name))
	d := hex.EncodeToString(sum[:16])
	return fmt.Sprintf("%s-%s-%s-%s-%s", d[0:8], d[8:12], d[12:16], d[16:20], d[20:32])
}

func (f fixture) balance(t *testing.T, id ledger.AccountID) int64 {
	t.Helper()
	b, err := f.store.Balance(f.ctx, id)
	if err != nil {
		t.Fatalf("Balance(%s): %v", id, err)
	}
	return b.Minor()
}

func (f fixture) assertHealthy(t *testing.T) {
	t.Helper()
	drift, err := f.store.Audit(t.Context())
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(drift) != 0 {
		t.Fatalf("balances drifted from entries: %+v", drift)
	}
	totals, err := f.store.TotalByAsset(f.ctx)
	if err != nil {
		t.Fatalf("TotalByAsset: %v", err)
	}
	for asset, total := range totals {
		if total != 0 {
			t.Fatalf("%s totals %d across all accounts, want 0: value was created", asset, total)
		}
	}
	breaks, err := f.store.VerifyAllChains(f.ctx)
	if err != nil {
		t.Fatalf("VerifyAllChains: %v", err)
	}
	if len(breaks) != 0 {
		t.Fatalf("hash chain broken: %+v", breaks)
	}
}

// ── the basics ─────────────────────────────────────────────────────────────

func TestDepositAndPayment(t *testing.T) {
	f := newFixture(t, 10*oneTON)

	if got := f.balance(t, "user:1:ton"); got != 10*oneTON {
		t.Fatalf("balance = %d", got)
	}
	if got := f.balance(t, "chain:ton"); got != -10*oneTON {
		t.Fatalf("external = %d, want -10 TON: value entering the wallet is owed by the outside", got)
	}

	f.transfer(t, "tx_pay", "k_pay", "purchase", "user:1:ton", "revenue:ton", 3*oneTON)
	if got := f.balance(t, "user:1:ton"); got != 7*oneTON {
		t.Fatalf("balance after payment = %d", got)
	}
	f.assertHealthy(t)
}

func TestInsufficientFundsLeavesNothingBehind(t *testing.T) {
	f := newFixture(t, 2*oneTON)

	_, err := f.post("tx_over", "k_over", "purchase", "user:1:ton", "revenue:ton", 5*oneTON)
	if err == nil {
		t.Fatal("spending more than the balance must fail")
	}
	if !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("error = %v, want ErrInsufficientFunds so a caller can tell this apart", err)
	}
	if got := f.balance(t, "user:1:ton"); got != 2*oneTON {
		t.Fatalf("a refused posting moved money: %d", got)
	}
	if _, found, err := f.store.ByIdempotencyKey(f.ctx, "k_over"); err != nil || found {
		t.Fatal("a refused posting must not burn its idempotency key")
	}
	f.assertHealthy(t)
}

func TestUnbalancedPostingIsRefused(t *testing.T) {
	f := newFixture(t, 10*oneTON)

	_, err := f.store.Post(f.ctx, ledger.Transaction{
		ID:             ledger.TxID(uuidFor("tx_bad")),
		IdempotencyKey: "k_bad",
		Reason:         "purchase",
		CreatedAt:      time.Now().UTC(),
		Entries: []ledger.Entry{
			{Account: "user:1:ton", Amount: amt(-oneTON)},
			{Account: "revenue:ton", Amount: amt(oneTON - 1)},
		},
	})
	if err == nil {
		t.Fatal("an unbalanced posting must be refused")
	}
	f.assertHealthy(t)
}

// ── idempotency, including the race botpay had ─────────────────────────────

func TestReplayReturnsTheOriginal(t *testing.T) {
	f := newFixture(t, 10*oneTON)

	first := f.transfer(t, "tx_a", "k_pay", "purchase", "user:1:ton", "revenue:ton", 3*oneTON)
	if first.Replayed {
		t.Fatal("the first posting is not a replay")
	}

	second, err := f.post("tx_b", "k_pay", "purchase", "user:1:ton", "revenue:ton", 3*oneTON)
	if err != nil {
		t.Fatalf("a replay must not error: %v", err)
	}
	if !second.Replayed {
		t.Fatal("the second posting must be reported as a replay")
	}
	if second.Transaction.ID != first.Transaction.ID {
		t.Fatalf("replay returned %s, want the original %s", second.Transaction.ID, first.Transaction.ID)
	}
	if got := f.balance(t, "user:1:ton"); got != 7*oneTON {
		t.Fatalf("balance = %d: the payment was applied twice", got)
	}
	f.assertHealthy(t)
}

func TestReusingAKeyForDifferentWorkConflicts(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	f.transfer(t, "tx_a", "k_shared", "purchase", "user:1:ton", "revenue:ton", oneTON)

	_, err := f.post("tx_b", "k_shared", "purchase", "user:1:ton", "revenue:ton", 2*oneTON)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict: the same key for a different amount is not a replay", err)
	}
}

// TestConcurrentRetriesChargeOnce is the regression test for botpay's Deduct.
//
// Over there the duplicate check ran before the row lock, so two identical
// retries arriving together could both miss it and both debit. Here the check
// is inside the lock, so exactly one of them does the work.
func TestConcurrentRetriesChargeOnce(t *testing.T) {
	f := newFixture(t, 10*oneTON)

	const attempts = 16
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		applied int
		replays int
		failed  []error
	)
	start := make(chan struct{})

	for i := range attempts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			res, err := f.post(fmt.Sprintf("tx_retry_%d", i), "k_retry", "purchase",
				"user:1:ton", "revenue:ton", 3*oneTON)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				failed = append(failed, err)
			case res.Replayed:
				replays++
			default:
				applied++
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if len(failed) != 0 {
		t.Fatalf("no retry should error, got %d: %v", len(failed), failed[0])
	}
	if applied != 1 {
		t.Fatalf("the effect was applied %d times, want exactly 1", applied)
	}
	if replays != attempts-1 {
		t.Fatalf("replays = %d, want %d", replays, attempts-1)
	}
	if got := f.balance(t, "user:1:ton"); got != 7*oneTON {
		t.Fatalf("balance = %d, want 7 TON: %d concurrent retries charged more than once", got, attempts)
	}
	f.assertHealthy(t)
}

// TestConcurrentSpendingCannotOverdraw runs distinct payments that together
// exceed the balance. Some must fail; the balance must never go below zero.
func TestConcurrentSpendingCannotOverdraw(t *testing.T) {
	f := newFixture(t, 10*oneTON)

	const attempts = 12 // 12 × 1 TON against a 10 TON balance
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		succeeded int
		refused   int
	)
	start := make(chan struct{})

	for i := range attempts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := f.post(fmt.Sprintf("tx_spend_%d", i), fmt.Sprintf("k_spend_%d", i),
				"purchase", "user:1:ton", "revenue:ton", oneTON)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				refused++
				return
			}
			succeeded++
		}(i)
	}
	close(start)
	wg.Wait()

	if succeeded > 10 {
		t.Fatalf("%d payments of 1 TON succeeded against a 10 TON balance", succeeded)
	}
	if succeeded+refused != attempts {
		t.Fatalf("accounted for %d of %d attempts", succeeded+refused, attempts)
	}
	got := f.balance(t, "user:1:ton")
	if got < 0 {
		t.Fatalf("balance went negative: %d", got)
	}
	if want := int64(10-succeeded) * oneTON; got != want {
		t.Fatalf("balance = %d, want %d after %d successful payments", got, want, succeeded)
	}
	f.assertHealthy(t)
}

// TestConcurrentTransfersBetweenTwoUsersDoNotDeadlock drives transfers in both
// directions at once. Without a fixed lock order these deadlock; with accounts
// locked in sorted order they serialize.
func TestConcurrentTransfersBetweenTwoUsersDoNotDeadlock(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	f.transfer(t, "tx_fund2", "k_fund2", "deposit", "chain:ton", "user:2:ton", 10*oneTON)

	const rounds = 20
	var wg sync.WaitGroup
	errs := make(chan error, rounds*2)
	start := make(chan struct{})

	for i := range rounds {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			<-start
			if _, err := f.post(fmt.Sprintf("tx_ab_%d", i), fmt.Sprintf("k_ab_%d", i),
				"transfer", "user:1:ton", "user:2:ton", oneTON/10); err != nil {
				errs <- err
			}
		}(i)
		go func(i int) {
			defer wg.Done()
			<-start
			if _, err := f.post(fmt.Sprintf("tx_ba_%d", i), fmt.Sprintf("k_ba_%d", i),
				"transfer", "user:2:ton", "user:1:ton", oneTON/10); err != nil {
				errs <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("a transfer failed, most likely a deadlock: %v", err)
	}
	// Every 0.1 TON sent one way was matched the other way.
	if got := f.balance(t, "user:1:ton"); got != 10*oneTON {
		t.Fatalf("user 1 = %d, want 10 TON", got)
	}
	f.assertHealthy(t)
}

// ── tamper evidence ────────────────────────────────────────────────────────

func TestVerifyChainDetectsAnEditedAmount(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	f.transfer(t, "tx_pay", "k_pay", "purchase", "user:1:ton", "revenue:ton", 3*oneTON)

	if breaks, err := f.store.VerifyAllChains(f.ctx); err != nil || len(breaks) != 0 {
		t.Fatalf("a healthy ledger must verify: %v %+v", err, breaks)
	}

	// Someone with database access edits an amount directly — the thing the
	// hash chain exists to catch.
	if _, err := f.store.pool.Exec(f.ctx,
		`update entries set minor = minor - 1000000 where account_id = 'user:1:ton' and account_seq = 2`); err != nil {
		t.Fatalf("tamper: %v", err)
	}

	broke, err := f.store.VerifyChain(f.ctx, "user:1:ton")
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if broke == nil {
		t.Fatal("an edited amount must break the chain")
	}
	if broke.AccountSeq != 2 {
		t.Fatalf("break reported at seq %d, want 2", broke.AccountSeq)
	}
}

func TestAuditDetectsADriftedBalance(t *testing.T) {
	f := newFixture(t, 10*oneTON)

	// The projection is edited without a matching entry — botpay's shape of
	// failure, where the balance column was the truth and could be moved alone.
	if _, err := f.store.pool.Exec(f.ctx,
		`update balances set minor = minor + 5000000000 where account_id = 'user:1:ton'`); err != nil {
		t.Fatalf("tamper: %v", err)
	}

	drift, err := f.store.Audit(f.ctx)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(drift) != 1 || drift[0].Account != "user:1:ton" {
		t.Fatalf("drift = %+v, want one row for user:1:ton", drift)
	}
	if drift[0].Projected-drift[0].Derived != 5*oneTON {
		t.Fatalf("drift amount = %d", drift[0].Projected-drift[0].Derived)
	}
}

// ── schema-level guards, reached through the store ─────────────────────────

func TestDatabaseRefusesAnExternalCreditAccount(t *testing.T) {
	f := newFixture(t, 0)
	err := f.store.OpenAccount(f.ctx, ledger.Account{
		ID: "chain:credit", Owner: "platform", Asset: money.AssetCredit,
		Type: ledger.TypeExternal, AllowNegative: true,
	})
	if err == nil {
		t.Fatal("CREDIT is not withdrawable, so it has no outside to reach")
	}
}

func TestDatabaseRefusesANegativeUserAccount(t *testing.T) {
	f := newFixture(t, 0)
	err := f.store.OpenAccount(f.ctx, ledger.Account{
		ID: "user:9:ton", Owner: "9", Asset: money.AssetTON,
		Type: ledger.TypeUser, AllowNegative: true,
	})
	if err == nil {
		t.Fatal("a user account may never be allowed to go negative")
	}
}

func TestRegistryComesFromTheDatabase(t *testing.T) {
	f := newFixture(t, 0)

	if !f.store.Registry().IsEnabled(money.AssetTON) {
		t.Fatal("TON must be enabled")
	}
	if f.store.Registry().IsWithdrawable(money.AssetCredit) {
		t.Fatal("CREDIT must not be withdrawable")
	}

	// Turning the internal currency on is a row update plus a reload — no
	// deploy, and no second copy of the truth in Go.
	if _, err := f.store.pool.Exec(f.ctx, `update assets set enabled = true where asset = 'CREDIT'`); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ReloadRegistry(f.ctx); err != nil {
		t.Fatalf("ReloadRegistry: %v", err)
	}
	if !f.store.Registry().IsEnabled(money.AssetCredit) {
		t.Fatal("the reload did not pick up the change")
	}
	if f.store.Registry().IsWithdrawable(money.AssetCredit) {
		t.Fatal("enabling must not have granted withdrawability")
	}
}

func TestAccountHistoryReadsBackTheStatement(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	f.transfer(t, "tx_pay", "k_pay", "purchase", "user:1:ton", "revenue:ton", 3*oneTON)

	rows, err := f.store.AccountHistory(f.ctx, "user:1:ton", 10)
	if err != nil {
		t.Fatalf("AccountHistory: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("history rows = %d, want 2", len(rows))
	}
	// Newest first.
	if rows[0].Reason != "purchase" || rows[0].Amount.Minor() != -3*oneTON {
		t.Fatalf("latest row = %+v", rows[0])
	}
	if rows[0].BalanceAfter.Minor() != 7*oneTON {
		t.Fatalf("balance_after = %d, want 7 TON", rows[0].BalanceAfter.Minor())
	}
}

// The treasury is opened with AllowNegative and never funded; paying a user
// out of it must work, leave it negative, and keep the books balanced, while an
// ordinary user with too little is still refused by the same payer.
func TestAnUnfundedAllowNegativeSystemAccountPaysThroughThePayer(t *testing.T) {
	f := newFixture(t, 1*oneTON)
	if err := f.store.OpenAccount(f.ctx, ledger.Account{
		ID: "system:treasury:TON", Owner: "platform", Asset: money.AssetTON,
		Type: ledger.TypeSystem, AllowNegative: true,
	}); err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	payer, err := policy.NewPayer(f.store, f.store.Registry(), []money.Asset{money.AssetTON})
	if err != nil {
		t.Fatalf("NewPayer: %v", err)
	}
	treasury := policy.Accounts{money.AssetTON: "system:treasury:TON"}
	user2 := policy.Accounts{money.AssetTON: "user:2:ton"}

	if _, _, err := payer.Pay(f.ctx, ledger.TxID(uuidFor("tx_topup")), "k_topup", "topup",
		treasury, user2, ton(5*oneTON), time.Now().UTC()); err != nil {
		t.Fatalf("Pay from the treasury: %v", err)
	}
	if got := f.balance(t, "system:treasury:TON"); got != -5*oneTON {
		t.Fatalf("treasury = %d, want -5 TON", got)
	}
	if got := f.balance(t, "user:2:ton"); got != 5*oneTON {
		t.Fatalf("user 2 = %d, want 5 TON", got)
	}

	// user:1 holds 1 TON and may not spend 2.
	_, _, err = payer.Pay(f.ctx, ledger.TxID(uuidFor("tx_over")), "k_over", "purchase",
		policy.Accounts{money.AssetTON: "user:1:ton"}, treasury, ton(2*oneTON), time.Now().UTC())
	if err == nil {
		t.Fatal("a user paid more than they hold")
	}
	if got := f.balance(t, "user:1:ton"); got != 1*oneTON {
		t.Fatalf("user 1 = %d, want unchanged 1 TON", got)
	}
	if drift, err := f.store.Audit(f.ctx); err != nil || len(drift) != 0 {
		t.Fatalf("Audit: drift=%v err=%v", drift, err)
	}
}

// The ads escrow is a system account without AllowNegative. On the real
// database: a payout past the balance is refused (by the ledger, and the CHECK
// on balances behind it), and many payouts racing for the same money together
// never take out more than was paid in.
func TestAdsEscrowNeverGoesNegativeEvenUnderConcurrentPayouts(t *testing.T) {
	f := newFixture(t, 10*oneTON)
	if err := f.store.OpenAccount(f.ctx, ledger.Account{
		ID: "system:ads:ton", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeSystem,
	}); err != nil {
		t.Fatal(err)
	}
	f.transfer(t, "tx_ads_budget", "k_ads_budget", "ads_budget", "user:1:ton", "system:ads:ton", 5*oneTON)

	if _, err := f.post("tx_ads_over", "k_ads_over", "ads_payout", "system:ads:ton", "user:2:ton", 6*oneTON); err == nil {
		t.Fatal("a payout larger than the escrow was accepted")
	}
	if got := f.balance(t, "system:ads:ton"); got != 5*oneTON {
		t.Fatalf("escrow = %d after a refused payout", got)
	}

	// 20 payouts of 0.5 TON race for 5 TON: exactly 10 may win.
	const n = 20
	var wg sync.WaitGroup
	var ok atomic.Int64
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := f.post(fmt.Sprintf("tx_ads_race_%d", i), fmt.Sprintf("k_ads_race_%d", i), "ads_payout",
				"system:ads:ton", "user:2:ton", oneTON/2); err == nil {
				ok.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if ok.Load() != 10 {
		t.Fatalf("%d payouts succeeded, want exactly 10", ok.Load())
	}
	if got := f.balance(t, "system:ads:ton"); got != 0 {
		t.Fatalf("escrow = %d, want 0", got)
	}
	if got := f.balance(t, "user:2:ton"); got != 5*oneTON {
		t.Fatalf("payee = %d, want 5 TON", got)
	}
	f.assertHealthy(t)
}
