package policy

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

var ctx = context.Background()

var at = time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)

const (
	oneTON = 1_000_000_000
)

func ton(v int64) money.Positive    { return money.MustPositive(money.AssetTON, v) }
func credit(v int64) money.Positive { return money.MustPositive(money.AssetCredit, v) }

type env struct {
	ledger *ledger.Ledger
	payer  *Payer
	user   Accounts
	payee  Accounts
}

// setup builds a wallet where user:1 holds both assets and the platform has a
// revenue account for each.
func setup(t *testing.T, tonBalance, creditBalance int64) env {
	t.Helper()
	r := money.NewRegistry()
	if err := r.Enable(money.AssetCredit); err != nil {
		t.Fatal(err)
	}
	l := ledger.New(r)

	accounts := []ledger.Account{
		{ID: "chain:ton", Asset: money.AssetTON, Type: ledger.TypeExternal, AllowNegative: true},
		{ID: "issue:credit", Asset: money.AssetCredit, Type: ledger.TypeSystem, AllowNegative: true},
		{ID: "revenue:ton", Asset: money.AssetTON, Type: ledger.TypeSystem},
		{ID: "revenue:credit", Asset: money.AssetCredit, Type: ledger.TypeSystem},
		{ID: "user:1:ton", Asset: money.AssetTON, Type: ledger.TypeUser},
		{ID: "user:1:credit", Asset: money.AssetCredit, Type: ledger.TypeUser},
	}
	for _, a := range accounts {
		if err := l.OpenAccount(a); err != nil {
			t.Fatalf("OpenAccount %s: %v", a.ID, err)
		}
	}
	if tonBalance > 0 {
		if _, err := l.Transfer("tx_fund_ton", "k_fund_ton", "deposit",
			"chain:ton", "user:1:ton", ton(tonBalance), at); err != nil {
			t.Fatal(err)
		}
	}
	if creditBalance > 0 {
		if _, err := l.Transfer("tx_fund_credit", "k_fund_credit", "credit.grant",
			"issue:credit", "user:1:credit", credit(creditBalance), at); err != nil {
			t.Fatal(err)
		}
	}

	p, err := NewPayer(ledger.InMemory{L: l}, r, []money.Asset{money.AssetCredit, money.AssetTON})
	if err != nil {
		t.Fatalf("NewPayer: %v", err)
	}

	return env{
		ledger: l,
		payer:  p,
		user:   Accounts{money.AssetTON: "user:1:ton", money.AssetCredit: "user:1:credit"},
		payee:  Accounts{money.AssetTON: "revenue:ton", money.AssetCredit: "revenue:credit"},
	}
}

func balance(t *testing.T, l *ledger.Ledger, id ledger.AccountID) int64 {
	t.Helper()
	b, err := l.Balance(id)
	if err != nil {
		t.Fatalf("Balance(%s): %v", id, err)
	}
	return b.Minor()
}

func TestCreditIsSpentBeforeTON(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)

	steps, err := e.payer.Plan(ctx, e.user, ton(5*oneTON))
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("expected the price to be split across two assets, got %d step(s)", len(steps))
	}
	if steps[0].Asset != money.AssetCredit || steps[0].Amount.Minor() != 3*oneTON {
		t.Fatalf("first step = %v %d, want all 3 credit", steps[0].Asset, steps[0].Amount.Minor())
	}
	if steps[1].Asset != money.AssetTON || steps[1].Amount.Minor() != 2*oneTON {
		t.Fatalf("second step = %v %d, want the remaining 2 TON", steps[1].Asset, steps[1].Amount.Minor())
	}
}

func TestPayMovesExactlyThePlannedAmounts(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)

	_, steps, err := e.payer.Pay(ctx, "tx_pay", "k_pay", "purchase", e.user, e.payee, ton(5*oneTON), at)
	if err != nil {
		t.Fatalf("Pay: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("steps = %d", len(steps))
	}

	if got := balance(t, e.ledger, "user:1:credit"); got != 0 {
		t.Fatalf("credit balance = %d, want 0: credit is spent first and to the last unit", got)
	}
	if got := balance(t, e.ledger, "user:1:ton"); got != 8*oneTON {
		t.Fatalf("TON balance = %d, want 8 TON", got)
	}
	if got := balance(t, e.ledger, "revenue:credit"); got != 3*oneTON {
		t.Fatalf("revenue credit = %d", got)
	}
	if got := balance(t, e.ledger, "revenue:ton"); got != 2*oneTON {
		t.Fatalf("revenue TON = %d", got)
	}
	if err := e.ledger.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
}

func TestPayIsOneAtomicTransaction(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)

	res, _, err := e.payer.Pay(ctx, "tx_pay", "k_pay", "purchase", e.user, e.payee, ton(5*oneTON), at)
	if err != nil {
		t.Fatalf("Pay: %v", err)
	}
	// Four entries in one transaction: debit+credit for each of the two assets.
	if n := len(res.Transaction.Entries); n != 4 {
		t.Fatalf("entries = %d, want 4 in a single transaction", n)
	}
	if n := len(e.ledger.History()); n != 3 {
		t.Fatalf("history = %d transactions, want 2 fundings + 1 payment", n)
	}

	totals, err := e.ledger.TotalByAsset()
	if err != nil {
		t.Fatal(err)
	}
	for asset, total := range totals {
		if total.Minor() != 0 {
			t.Fatalf("%s totals %d across all accounts, want 0", asset, total.Minor())
		}
	}
}

func TestCreditAloneCoversASmallPrice(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)

	_, steps, err := e.payer.Pay(ctx, "tx_pay", "k_pay", "purchase", e.user, e.payee, ton(oneTON), at)
	if err != nil {
		t.Fatalf("Pay: %v", err)
	}
	if len(steps) != 1 || steps[0].Asset != money.AssetCredit {
		t.Fatalf("a price the credit covers must not touch TON, got %+v", steps)
	}
	if got := balance(t, e.ledger, "user:1:ton"); got != 10*oneTON {
		t.Fatalf("TON was touched: %d", got)
	}
}

func TestPaymentBeyondTheCombinedBalanceIsRefused(t *testing.T) {
	e := setup(t, 2*oneTON, 1*oneTON)

	if _, err := e.payer.Plan(ctx, e.user, ton(4*oneTON)); err == nil {
		t.Fatal("a price above credit+TON must be refused")
	}
	_, _, err := e.payer.Pay(ctx, "tx_pay", "k_pay", "purchase", e.user, e.payee, ton(4*oneTON), at)
	if err == nil {
		t.Fatal("Pay must refuse too")
	}
	if got := balance(t, e.ledger, "user:1:ton"); got != 2*oneTON {
		t.Fatalf("a refused payment moved TON: %d", got)
	}
	if got := balance(t, e.ledger, "user:1:credit"); got != oneTON {
		t.Fatalf("a refused payment moved credit: %d", got)
	}
}

func TestDisabledCreditIsSkippedRatherThanFailing(t *testing.T) {
	r := money.NewRegistry() // CREDIT is disabled by default
	l := ledger.New(r)
	for _, a := range []ledger.Account{
		{ID: "chain:ton", Asset: money.AssetTON, Type: ledger.TypeExternal, AllowNegative: true},
		{ID: "revenue:ton", Asset: money.AssetTON, Type: ledger.TypeSystem},
		{ID: "user:1:ton", Asset: money.AssetTON, Type: ledger.TypeUser},
		{ID: "user:1:credit", Asset: money.AssetCredit, Type: ledger.TypeUser},
	} {
		if err := l.OpenAccount(a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.Transfer("tx_f", "k_f", "deposit", "chain:ton", "user:1:ton", ton(5*oneTON), at); err != nil {
		t.Fatal(err)
	}
	p, err := NewPayer(ledger.InMemory{L: l}, r, []money.Asset{money.AssetCredit, money.AssetTON})
	if err != nil {
		t.Fatal(err)
	}

	steps, err := p.Plan(ctx, Accounts{money.AssetTON: "user:1:ton", money.AssetCredit: "user:1:credit"}, ton(oneTON))
	if err != nil {
		t.Fatalf("a disabled asset must be skipped, not fatal: %v", err)
	}
	if len(steps) != 1 || steps[0].Asset != money.AssetTON {
		t.Fatalf("steps = %+v, want TON only", steps)
	}
}

func TestSpendableAndWithdrawableDiffer(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)

	spendable, err := e.payer.Spendable(ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	if spendable.Minor() != 13*oneTON {
		t.Fatalf("spendable = %d, want 13 TON worth", spendable.Minor())
	}

	withdrawable, err := e.payer.Withdrawable(ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	if withdrawable.Minor() != 10*oneTON {
		t.Fatalf("withdrawable = %d, want only the 10 real TON", withdrawable.Minor())
	}
	if spendable.Minor() == withdrawable.Minor() {
		t.Fatal("credit must count toward spending but not toward cashing out")
	}
}

func TestReplayedPaymentDoesNotChargeTwice(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)

	if _, _, err := e.payer.Pay(ctx, "tx_a", "k_pay", "purchase", e.user, e.payee, ton(5*oneTON), at); err != nil {
		t.Fatal(err)
	}
	res, _, err := e.payer.Pay(ctx, "tx_b", "k_pay", "purchase", e.user, e.payee, ton(5*oneTON), at)
	if err != nil {
		t.Fatalf("a replay must not error: %v", err)
	}
	if !res.Replayed {
		t.Fatal("the second call must be reported as a replay")
	}
	if got := balance(t, e.ledger, "user:1:ton"); got != 8*oneTON {
		t.Fatalf("TON = %d: the payment was applied twice", got)
	}
}

func TestPriceMustBeInTheQuoteAsset(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)
	if _, err := e.payer.Plan(ctx, e.user, credit(oneTON)); err == nil {
		t.Fatal("a price quoted in CREDIT must be refused by a TON-quoting payer")
	}
}

func TestPayerRequiresMatchingScales(t *testing.T) {
	r := money.NewRegistry()
	l := ledger.New(r)

	// A hypothetical two-decimal asset cannot sit at parity with nine-decimal
	// TON; building the payer must fail rather than mispricing every payment.
	if _, err := NewPayer(ledger.InMemory{L: l}, r, []money.Asset{money.Asset("DOGE"), money.AssetTON}); err == nil {
		t.Fatal("an unknown asset in the spend order must fail")
	}
	if _, err := NewPayer(ledger.InMemory{L: l}, r, nil); err == nil {
		t.Fatal("an empty spend order must fail")
	}
	if _, err := NewPayer(ledger.InMemory{L: l}, r, []money.Asset{money.AssetTON, money.AssetTON}); err == nil {
		t.Fatal("a repeated asset in the spend order must fail")
	}
}

func TestPayeeMissingAnAssetAccountIsRefused(t *testing.T) {
	e := setup(t, 10*oneTON, 3*oneTON)
	onlyTON := Accounts{money.AssetTON: "revenue:ton"}

	_, _, err := e.payer.Pay(ctx, "tx_pay", "k_pay", "purchase", e.user, onlyTON, ton(5*oneTON), at)
	if err == nil {
		t.Fatal("credit with nowhere to land must be refused, not dropped")
	}
	if got := balance(t, e.ledger, "user:1:credit"); got != 3*oneTON {
		t.Fatalf("a refused payment moved credit: %d", got)
	}
}

// treasuryEnv adds platform spending accounts that, like system:treasury in
// walletd, are opened with AllowNegative and never funded.
func treasuryEnv(t *testing.T, tonBalance, creditBalance int64) (env, Accounts) {
	t.Helper()
	e := setup(t, 10*oneTON, 0)
	for _, a := range []ledger.Account{
		{ID: "treasury:ton", Asset: money.AssetTON, Type: ledger.TypeSystem, AllowNegative: true},
		{ID: "treasury:credit", Asset: money.AssetCredit, Type: ledger.TypeSystem, AllowNegative: true},
	} {
		if err := e.ledger.OpenAccount(a); err != nil {
			t.Fatal(err)
		}
	}
	if tonBalance > 0 {
		if _, err := e.ledger.Transfer("tx_t_ton", "k_t_ton", "fund", "chain:ton", "treasury:ton", ton(tonBalance), at); err != nil {
			t.Fatal(err)
		}
	}
	if creditBalance > 0 {
		if _, err := e.ledger.Transfer("tx_t_cr", "k_t_cr", "fund", "issue:credit", "treasury:credit", credit(creditBalance), at); err != nil {
			t.Fatal(err)
		}
	}
	return e, Accounts{money.AssetTON: "treasury:ton", money.AssetCredit: "treasury:credit"}
}

func TestAllowNegativeAccountWithZeroBalancePaysInTheQuotedAssetOnly(t *testing.T) {
	e, treasury := treasuryEnv(t, 0, 0)

	if _, _, err := e.payer.Pay(ctx, "tx_p", "k_p", "topup", treasury, e.user, ton(5*oneTON), at); err != nil {
		t.Fatalf("Pay from an unfunded AllowNegative account: %v", err)
	}
	if got := balance(t, e.ledger, "treasury:ton"); got != -5*oneTON {
		t.Fatalf("treasury TON = %d, want -5 units", got)
	}
	if got := balance(t, e.ledger, "treasury:credit"); got != 0 {
		t.Fatalf("treasury CREDIT = %d, want untouched: a TON price is never paid in credit", got)
	}
	if got := balance(t, e.ledger, "user:1:ton"); got != 15*oneTON {
		t.Fatalf("user TON = %d, want 15 units", got)
	}
	if got := balance(t, e.ledger, "user:1:credit"); got != 0 {
		t.Fatalf("user credit = %d, want 0", got)
	}
	if err := e.ledger.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
}

func TestPositiveCreditIsSpentFirstThenTONGoesNegative(t *testing.T) {
	e, treasury := treasuryEnv(t, 0, 2*oneTON)

	steps, err := e.payer.Plan(ctx, treasury, ton(5*oneTON))
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(steps) != 2 ||
		steps[0].Asset != money.AssetCredit || steps[0].Amount.Minor() != 2*oneTON ||
		steps[1].Asset != money.AssetTON || steps[1].Amount.Minor() != 3*oneTON {
		t.Fatalf("steps = %+v, want 2 credit then 3 TON", steps)
	}
	if _, _, err := e.payer.Pay(ctx, "tx_p", "k_p", "topup", treasury, e.user, ton(5*oneTON), at); err != nil {
		t.Fatalf("Pay: %v", err)
	}
	if got := balance(t, e.ledger, "treasury:credit"); got != 0 {
		t.Fatalf("treasury credit = %d, want exactly 0: it must never go below zero", got)
	}
	if got := balance(t, e.ledger, "treasury:ton"); got != -3*oneTON {
		t.Fatalf("treasury TON = %d, want -3 units", got)
	}
	if err := e.ledger.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
}

func TestUserAccountIsStillRefusedAndNeverGoesNegative(t *testing.T) {
	e := setup(t, 2*oneTON, 1*oneTON)

	_, _, err := e.payer.Pay(ctx, "tx_p", "k_p", "purchase", e.user, e.payee, ton(5*oneTON), at)
	if err == nil {
		t.Fatal("a user with 3 units paid a price of 5")
	}
	want := "policy: insufficient funds: 2000000000 minor units of the price are uncovered"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
	if got := balance(t, e.ledger, "user:1:ton"); got != 2*oneTON {
		t.Fatalf("TON = %d, nothing should have moved", got)
	}
	if got := balance(t, e.ledger, "user:1:credit"); got != 1*oneTON {
		t.Fatalf("credit = %d, nothing should have moved", got)
	}

	// A user account cannot be opened with AllowNegative, so Plan can never
	// treat one as unbounded.
	bad := ledger.Account{ID: "user:2:ton", Asset: money.AssetTON, Type: ledger.TypeUser, AllowNegative: true}
	if err := e.ledger.OpenAccount(bad); err == nil {
		t.Fatal("ledger accepted an AllowNegative user account")
	}
	empty := Accounts{money.AssetTON: "user:2:ton"}
	if _, err := e.payer.Plan(ctx, empty, ton(1)); err == nil {
		t.Fatal("Plan covered a price from a missing account")
	}
}

func TestSpendOrderIsUnchangedForNormalPayers(t *testing.T) {
	e := setup(t, 10*oneTON, 4*oneTON)

	steps, err := e.payer.Plan(ctx, e.user, ton(6*oneTON))
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 ||
		steps[0].Asset != money.AssetCredit || steps[0].Amount.Minor() != 4*oneTON ||
		steps[1].Asset != money.AssetTON || steps[1].Amount.Minor() != 2*oneTON {
		t.Fatalf("steps = %+v, want 4 credit then 2 TON", steps)
	}
}

// system:ads is opened without AllowNegative. Through the payer it behaves like
// any account that is not the platform's treasury: it spends what it holds, and
// a price larger than that is refused, not covered by going negative.
func TestSystemAccountWithoutAllowNegativeCannotCoverAPrice(t *testing.T) {
	e := setup(t, 10*oneTON, 0)
	for _, a := range []ledger.Account{
		{ID: "ads:ton", Asset: money.AssetTON, Type: ledger.TypeSystem},
		{ID: "ads:credit", Asset: money.AssetCredit, Type: ledger.TypeSystem},
	} {
		if err := e.ledger.OpenAccount(a); err != nil {
			t.Fatal(err)
		}
	}
	ads := Accounts{money.AssetTON: "ads:ton", money.AssetCredit: "ads:credit"}

	if _, _, err := e.payer.Pay(ctx, "tx_e", "k_e", "ads_payout", ads, e.user, ton(oneTON), at); err == nil {
		t.Fatal("an empty ads account paid")
	}
	if _, err := e.ledger.Transfer("tx_f", "k_f", "ads_budget", "chain:ton", "ads:ton", ton(2*oneTON), at); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.payer.Pay(ctx, "tx_s", "k_s", "ads_payout", ads, e.user, ton(3*oneTON), at); err == nil {
		t.Fatal("a price above the ads balance was covered")
	}
	if got := balance(t, e.ledger, "ads:ton"); got != 2*oneTON {
		t.Fatalf("ads = %d, want 2 units untouched by the refused payment", got)
	}
	if _, _, err := e.payer.Pay(ctx, "tx_ok", "k_ok", "ads_payout", ads, e.user, ton(2*oneTON), at); err != nil {
		t.Fatalf("paying exactly what the ads account holds: %v", err)
	}
	if got := balance(t, e.ledger, "ads:ton"); got != 0 {
		t.Fatalf("ads = %d, want 0", got)
	}
}
