package ledger

import (
	"testing"
	"time"

	"github.com/mrjvadi/wallet/internal/money"
)

var at = time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)

// ton builds the positive amount the public operations take.
func ton(v int64) money.Positive { return money.MustPositive(money.AssetTON, v) }

// amt builds a signed amount, for hand-assembling raw ledger entries.
func amt(v int64) money.Amount { return money.MustNew(money.AssetTON, v) }

// fixture builds a ledger with the four account kinds and funds the user with
// 10 TON, the way a real deposit would: out of the external account.
func fixture(t *testing.T) *Ledger {
	t.Helper()
	l := New(money.NewRegistry())

	accounts := []Account{
		{ID: "chain", Owner: "platform", Asset: money.AssetTON, Type: TypeExternal, AllowNegative: true},
		{ID: "fees", Owner: "platform", Asset: money.AssetTON, Type: TypeSystem},
		{ID: "user:1", Owner: "1", Asset: money.AssetTON, Type: TypeUser},
		{ID: "user:2", Owner: "2", Asset: money.AssetTON, Type: TypeUser},
		{ID: "hold:1", Owner: "1", Asset: money.AssetTON, Type: TypeHold},
	}
	for _, a := range accounts {
		if err := l.OpenAccount(a); err != nil {
			t.Fatalf("OpenAccount %s: %v", a.ID, err)
		}
	}

	if _, err := l.Transfer("tx_deposit", "key_deposit", "deposit", "chain", "user:1", ton(10_000_000_000), at); err != nil {
		t.Fatalf("funding deposit: %v", err)
	}
	return l
}

func mustBalance(t *testing.T, l *Ledger, id AccountID) int64 {
	t.Helper()
	b, err := l.Balance(id)
	if err != nil {
		t.Fatalf("Balance(%s): %v", id, err)
	}
	return b.Minor()
}

func TestDepositMovesValueInFromOutside(t *testing.T) {
	l := fixture(t)

	if got := mustBalance(t, l, "user:1"); got != 10_000_000_000 {
		t.Fatalf("user balance = %d", got)
	}
	// The external account went negative by exactly what entered the wallet.
	if got := mustBalance(t, l, "chain"); got != -10_000_000_000 {
		t.Fatalf("external balance = %d", got)
	}
	if err := l.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
}

func TestEveryAssetTotalsToZero(t *testing.T) {
	l := fixture(t)
	if _, err := l.Transfer("tx_pay", "key_pay", "purchase", "user:1", "fees", ton(2_500_000_000), at); err != nil {
		t.Fatalf("Transfer: %v", err)
	}

	totals, err := l.TotalByAsset()
	if err != nil {
		t.Fatalf("TotalByAsset: %v", err)
	}
	if got := totals[money.AssetTON].Minor(); got != 0 {
		t.Fatalf("TON across all accounts = %d, want 0: value was created or destroyed", got)
	}
}

func TestUnbalancedTransactionIsRejected(t *testing.T) {
	l := fixture(t)
	_, err := l.Post(Transaction{
		ID:             "tx_bad",
		IdempotencyKey: "key_bad",
		Reason:         "purchase",
		CreatedAt:      at,
		Entries: []Entry{
			{Account: "user:1", Amount: amt(-1_000_000_000)},
			{Account: "fees", Amount: amt(999_999_999)},
		},
	})
	if err == nil {
		t.Fatal("an unbalanced transaction must be rejected")
	}
	if got := mustBalance(t, l, "user:1"); got != 10_000_000_000 {
		t.Fatalf("a rejected posting must leave balances untouched, got %d", got)
	}
}

func TestInsufficientFundsIsRejectedAndLeavesNoTrace(t *testing.T) {
	l := fixture(t)
	_, err := l.Transfer("tx_over", "key_over", "purchase", "user:1", "fees", ton(20_000_000_000), at)
	if err == nil {
		t.Fatal("spending more than the balance must be rejected")
	}
	if got := mustBalance(t, l, "user:1"); got != 10_000_000_000 {
		t.Fatalf("balance changed after a rejected transfer: %d", got)
	}
	if got := mustBalance(t, l, "fees"); got != 0 {
		t.Fatalf("destination changed after a rejected transfer: %d", got)
	}
	if n := len(l.History()); n != 1 {
		t.Fatalf("history has %d transactions, want only the funding deposit", n)
	}
}

func TestExternalAccountMayGoNegativeButUserMayNot(t *testing.T) {
	l := New(money.NewRegistry())
	if err := l.OpenAccount(Account{ID: "chain", Asset: money.AssetTON, Type: TypeExternal, AllowNegative: true}); err != nil {
		t.Fatal(err)
	}
	if err := l.OpenAccount(Account{ID: "u", Asset: money.AssetTON, Type: TypeUser}); err != nil {
		t.Fatal(err)
	}

	if _, err := l.Transfer("tx1", "k1", "deposit", "chain", "u", ton(5), at); err != nil {
		t.Fatalf("the external account must be allowed to go negative: %v", err)
	}
	if _, err := l.Transfer("tx2", "k2", "withdrawal", "u", "chain", ton(6), at); err == nil {
		t.Fatal("a user account must never go negative")
	}
}

func TestUserAccountCannotBeOpenedWithAllowNegative(t *testing.T) {
	l := New(money.NewRegistry())
	err := l.OpenAccount(Account{ID: "u", Asset: money.AssetTON, Type: TypeUser, AllowNegative: true})
	if err == nil {
		t.Fatal("a user account marked AllowNegative must be rejected at open time")
	}
}

// ── the non-withdrawable rule ──────────────────────────────────────────────

func TestNonWithdrawableAssetHasNoExternalAccount(t *testing.T) {
	r := money.NewRegistry()
	if err := r.Enable(money.AssetCredit); err != nil {
		t.Fatal(err)
	}
	l := New(r)

	err := l.OpenAccount(Account{ID: "chain:credit", Asset: money.AssetCredit, Type: TypeExternal, AllowNegative: true})
	if err == nil {
		t.Fatal("CREDIT is not withdrawable, so an external account for it must be refused")
	}
}

func TestCreditCannotLeaveTheWalletEvenIfTheRuleChangesLater(t *testing.T) {
	// Open the external account while CREDIT is still withdrawable...
	r := money.NewRegistry()
	if err := r.Enable(money.AssetCredit); err != nil {
		t.Fatal(err)
	}
	if err := r.SetWithdrawable(money.AssetCredit, true); err != nil {
		t.Fatal(err)
	}
	l := New(r)
	for _, a := range []Account{
		{ID: "chain:credit", Asset: money.AssetCredit, Type: TypeExternal, AllowNegative: true},
		{ID: "u", Asset: money.AssetCredit, Type: TypeUser},
	} {
		if err := l.OpenAccount(a); err != nil {
			t.Fatal(err)
		}
	}
	credit := money.MustPositive(money.AssetCredit, 1_000_000_000)
	if _, err := l.Transfer("tx1", "k1", "issue", "chain:credit", "u", credit, at); err != nil {
		t.Fatal(err)
	}

	// ...then take the permission away. The account still exists, so the
	// posting check is what has to stop the withdrawal.
	if err := r.SetWithdrawable(money.AssetCredit, false); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Transfer("tx2", "k2", "withdrawal", "u", "chain:credit", credit, at); err == nil {
		t.Fatal("CREDIT must not be able to leave the wallet")
	}
	if got := mustBalance(t, l, "u"); got != 1_000_000_000 {
		t.Fatalf("the refused withdrawal moved money: %d", got)
	}
}

// ── idempotency ────────────────────────────────────────────────────────────

func TestReplayingAnIdempotencyKeyDoesNotApplyTwice(t *testing.T) {
	l := fixture(t)
	before := mustBalance(t, l, "user:1")

	first, err := l.Transfer("tx_a", "key_purchase", "purchase", "user:1", "fees", ton(1_000_000_000), at)
	if err != nil {
		t.Fatalf("first post: %v", err)
	}
	if first.Replayed {
		t.Fatal("the first post is not a replay")
	}

	// The caller retries with a fresh transaction id but the same key — exactly
	// what a NATS redelivery looks like.
	second, err := l.Transfer("tx_b", "key_purchase", "purchase", "user:1", "fees", ton(1_000_000_000), at)
	if err != nil {
		t.Fatalf("replay must succeed, not error: %v", err)
	}
	if !second.Replayed {
		t.Fatal("the second post must be reported as a replay")
	}
	if second.Transaction.ID != first.Transaction.ID {
		t.Fatalf("replay returned %q, want the original %q", second.Transaction.ID, first.Transaction.ID)
	}
	if got, want := mustBalance(t, l, "user:1"), before-1_000_000_000; got != want {
		t.Fatalf("balance = %d, want %d: the effect was applied twice", got, want)
	}
}

func TestReusingAKeyForDifferentWorkIsAConflict(t *testing.T) {
	l := fixture(t)
	if _, err := l.Transfer("tx_a", "key_shared", "purchase", "user:1", "fees", ton(1_000_000_000), at); err != nil {
		t.Fatalf("first post: %v", err)
	}
	_, err := l.Transfer("tx_b", "key_shared", "purchase", "user:1", "fees", ton(2_000_000_000), at)
	if err == nil {
		t.Fatal("reusing a key for a different amount must be a conflict, not a silent replay")
	}
}

func TestPostRequiresIdempotencyKeyAndReason(t *testing.T) {
	l := fixture(t)

	_, err := l.Post(Transaction{
		ID:        "tx_x",
		Reason:    "purchase",
		CreatedAt: at,
		Entries: []Entry{
			{Account: "user:1", Amount: amt(-1)},
			{Account: "fees", Amount: amt(1)},
		},
	})
	if err == nil {
		t.Fatal("a posting without an idempotency key must be rejected")
	}

	_, err = l.Post(Transaction{
		ID:             "tx_y",
		IdempotencyKey: "key_y",
		CreatedAt:      at,
		Entries: []Entry{
			{Account: "user:1", Amount: amt(-1)},
			{Account: "fees", Amount: amt(1)},
		},
	})
	if err == nil {
		t.Fatal("a posting without a reason must be rejected")
	}
}

func TestSingleEntryAndZeroEntryAreRejected(t *testing.T) {
	l := fixture(t)

	_, err := l.Post(Transaction{
		ID: "tx_single", IdempotencyKey: "k_single", Reason: "purchase", CreatedAt: at,
		Entries: []Entry{{Account: "user:1", Amount: amt(-1)}},
	})
	if err == nil {
		t.Fatal("a one-sided transaction is not double entry and must be rejected")
	}

	_, err = l.Post(Transaction{
		ID: "tx_zero", IdempotencyKey: "k_zero", Reason: "purchase", CreatedAt: at,
		Entries: []Entry{
			{Account: "user:1", Amount: amt(0)},
			{Account: "fees", Amount: amt(0)},
		},
	})
	if err == nil {
		t.Fatal("a zero entry carries no meaning and must be rejected")
	}
}

func TestEntryAssetMustMatchAccountAsset(t *testing.T) {
	r := money.NewRegistry()
	if err := r.Enable(money.AssetCredit); err != nil {
		t.Fatal(err)
	}
	l := New(r)
	if err := l.OpenAccount(Account{ID: "ton", Asset: money.AssetTON, Type: TypeSystem, AllowNegative: true}); err != nil {
		t.Fatal(err)
	}
	if err := l.OpenAccount(Account{ID: "credit", Asset: money.AssetCredit, Type: TypeUser}); err != nil {
		t.Fatal(err)
	}

	_, err := l.Post(Transaction{
		ID: "tx_mixed", IdempotencyKey: "k_mixed", Reason: "purchase", CreatedAt: at,
		Entries: []Entry{
			{Account: "ton", Amount: amt(-100)},
			{Account: "credit", Amount: amt(100)},
		},
	})
	if err == nil {
		t.Fatal("posting a TON entry against a CREDIT account must be rejected")
	}
}

func TestDisabledAssetCannotMove(t *testing.T) {
	l := New(money.NewRegistry())
	if err := l.OpenAccount(Account{ID: "src", Asset: money.AssetCredit, Type: TypeSystem, AllowNegative: true}); err != nil {
		t.Fatal(err)
	}
	if err := l.OpenAccount(Account{ID: "dst", Asset: money.AssetCredit, Type: TypeUser}); err != nil {
		t.Fatal(err)
	}

	amount := money.MustPositive(money.AssetCredit, 100)
	if _, err := l.Transfer("tx", "k", "issue", "src", "dst", amount, at); err == nil {
		t.Fatal("a disabled asset must not move")
	}
}

func TestUnknownAccountIsRejected(t *testing.T) {
	l := fixture(t)
	if _, err := l.Transfer("tx", "k", "purchase", "user:1", "nobody", ton(1), at); err == nil {
		t.Fatal("transferring to an account that does not exist must be rejected")
	}
}

func TestTransferRejectsSelfTransferAndUninitialisedAmount(t *testing.T) {
	l := fixture(t)

	if _, err := l.Transfer("tx3", "k3", "purchase", "user:1", "user:1", ton(5), at); err == nil {
		t.Fatal("transferring to the same account must be rejected")
	}
	// A declared-but-never-constructed Positive is the one way a zero can slip
	// through the type; Transfer must catch it.
	var zero money.Positive
	if _, err := l.Transfer("tx4", "k4", "purchase", "user:1", "fees", zero, at); err == nil {
		t.Fatal("an uninitialised amount must be rejected")
	}
}

func TestOpenAccountRejectsDuplicateAndUnknownAsset(t *testing.T) {
	l := fixture(t)

	if err := l.OpenAccount(Account{ID: "user:1", Asset: money.AssetTON, Type: TypeUser}); err == nil {
		t.Fatal("reopening an existing account must be rejected")
	}
	if err := l.OpenAccount(Account{ID: "x", Asset: money.Asset("DOGE"), Type: TypeUser}); err == nil {
		t.Fatal("an account in an unknown asset must be rejected")
	}
	if err := l.OpenAccount(Account{ID: "y", Asset: money.AssetTON, Type: AccountType("weird")}); err == nil {
		t.Fatal("an unknown account type must be rejected")
	}
}

func TestAccountHistoryOnlyIncludesTouchedAccounts(t *testing.T) {
	l := fixture(t)
	if _, err := l.Transfer("tx_pay", "key_pay", "purchase", "user:1", "fees", ton(1), at); err != nil {
		t.Fatal(err)
	}

	if n := len(l.AccountHistory("user:1")); n != 2 {
		t.Fatalf("user:1 history has %d entries, want 2", n)
	}
	if n := len(l.AccountHistory("user:2")); n != 0 {
		t.Fatalf("user:2 was never touched but has %d history entries", n)
	}
}

func TestHistoryIsACopy(t *testing.T) {
	l := fixture(t)
	h := l.History()
	h[0].Reason = "tampered"

	if l.History()[0].Reason != "deposit" {
		t.Fatal("mutating the returned history must not reach the ledger")
	}
}

// system:ads holds what advertisers paid in. It is a system account without
// AllowNegative: payouts, fees and refunds can move only what is there, and the
// transaction that would overdraw it leaves the ledger untouched.
func TestAdsEscrowRefusesToGoNegative(t *testing.T) {
	l := fixture(t)
	if err := l.OpenAccount(Account{ID: "ads", Owner: "platform", Asset: money.AssetTON, Type: TypeSystem}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Transfer("tx_budget", "k_budget", "ads_budget", "user:1", "ads", ton(100), at); err != nil {
		t.Fatalf("funding the escrow: %v", err)
	}
	if _, err := l.Transfer("tx_ok", "k_ok", "ads_payout", "ads", "user:2", ton(60), at); err != nil {
		t.Fatalf("payout within the escrow: %v", err)
	}
	if _, err := l.Transfer("tx_over", "k_over", "ads_payout", "ads", "user:2", ton(41), at); err == nil {
		t.Fatal("a payout larger than what remains in the escrow was accepted")
	}
	if got := mustBalance(t, l, "ads"); got != 40 {
		t.Fatalf("escrow = %d, want 40: the refused payout must not move anything", got)
	}
	if got := mustBalance(t, l, "user:2"); got != 60 {
		t.Fatalf("payee = %d, want 60", got)
	}
	// Exactly what is left can still go out, and the escrow stops at zero.
	if _, err := l.Transfer("tx_rest", "k_rest", "ads_refund", "ads", "user:1", ton(40), at); err != nil {
		t.Fatalf("paying out the exact remainder: %v", err)
	}
	if _, err := l.Transfer("tx_one", "k_one", "ads_fee", "ads", "fees", ton(1), at); err == nil {
		t.Fatal("an empty escrow paid something")
	}
}
