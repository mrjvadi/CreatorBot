package payapi

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/payapi/legacy"
	"github.com/mrjvadi/wallet/internal/policy"
)

const oneTON = 1_000_000_000

// The handlers run against the real in-memory ledger through the adapter the
// ledger package provides, so these tests exercise the actual posting rules
// rather than a stub that agrees with whatever the handler does.

type allowAll struct{}

func (allowAll) Authorize(context.Context, string, string, int64) bool { return true }

type denyAll struct{}

func (denyAll) Authorize(context.Context, string, string, int64) bool { return false }

type recorder struct {
	mu       sync.Mutex
	subjects []string
}

func (r *recorder) Publish(_ context.Context, subject string, _ any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.subjects = append(r.subjects, subject)
	return nil
}
func (r *recorder) count(subject string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.subjects {
		if s == subject {
			n++
		}
	}
	return n
}

type seqIDs struct {
	mu sync.Mutex
	n  int
}

func (s *seqIDs) NewTxID() (ledger.TxID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	return ledger.TxID(fmt.Sprintf("tx_%d", s.n)), nil
}

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC) }

type harness struct {
	api    *API
	ledger *ledger.Ledger
	pub    *recorder
}

// setup builds a wallet with the system accounts and funds one user.
func setup(t *testing.T, auth Authorizer, tonBalance int64) harness {
	t.Helper()
	r := money.NewRegistry()
	if err := r.Enable(money.AssetCredit); err != nil {
		t.Fatal(err)
	}
	l := ledger.New(r)

	for _, a := range []ledger.Account{
		{ID: "chain:ton", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeExternal, AllowNegative: true},
		{ID: IssuanceAccount, Owner: "platform", Asset: money.AssetCredit, Type: ledger.TypeSystem, AllowNegative: true},
		{ID: "system:revenue", Owner: "platform", Asset: money.AssetTON, Type: ledger.TypeSystem},
		{ID: "system:revenue:CREDIT", Owner: "platform", Asset: money.AssetCredit, Type: ledger.TypeSystem},
		{ID: UserAccount(1, money.AssetTON), Owner: "1", Asset: money.AssetTON, Type: ledger.TypeUser},
		{ID: UserAccount(1, money.AssetCredit), Owner: "1", Asset: money.AssetCredit, Type: ledger.TypeUser},
	} {
		if err := l.OpenAccount(a); err != nil {
			t.Fatalf("OpenAccount %s: %v", a.ID, err)
		}
	}
	if tonBalance > 0 {
		if _, err := l.Transfer("tx_fund", "k_fund", "deposit", "chain:ton",
			UserAccount(1, money.AssetTON), money.MustPositive(money.AssetTON, tonBalance), fixedClock{}.Now()); err != nil {
			t.Fatal(err)
		}
	}

	payer, err := policy.NewPayer(ledger.InMemory{L: l}, r, []money.Asset{money.AssetCredit, money.AssetTON})
	if err != nil {
		t.Fatal(err)
	}
	pub := &recorder{}
	return harness{
		api:    New(ledger.InMemory{L: l}, payer, auth, pub, &seqIDs{}, fixedClock{}, "system:revenue"),
		ledger: l,
		pub:    pub,
	}
}

func (h harness) balance(t *testing.T, id ledger.AccountID) int64 {
	t.Helper()
	b, err := h.ledger.Balance(id)
	if err != nil {
		t.Fatalf("Balance(%s): %v", id, err)
	}
	return b.Minor()
}

func deductReq(amountTON float64, ref string) legacy.DeductRequest {
	return legacy.DeductRequest{
		Request:   legacy.Request{ServiceID: "botmanager", ServiceKey: "k", TelegramID: 1},
		AmountTON: amountTON,
		Reason:    "plan:pro",
		Ref:       ref,
	}
}

// ── authorization ──────────────────────────────────────────────────────────

func TestAnUnauthorizedCallerGetsCodeOne(t *testing.T) {
	// Clients switch on the numeric code, not the message, so the code matters
	// more than the text.
	h := setup(t, denyAll{}, 10*oneTON)

	got := h.api.Deduct(context.Background(), deductReq(1, "ref"))
	if got.Success || got.Code != legacy.ErrCodeUnauthorized {
		t.Fatalf("deduct = %+v, want unauthorized", got)
	}
	if auth := h.api.Authorize(context.Background(),
		legacy.AuthorizeRequest{Request: legacy.Request{ServiceID: "x", TelegramID: 1}}); auth.Authorized {
		t.Fatal("authorize must say no")
	}
	if h.balance(t, UserAccount(1, money.AssetTON)) != 10*oneTON {
		t.Fatal("an unauthorized call must not move money")
	}
}

// ── deduct ─────────────────────────────────────────────────────────────────

func TestDeductChargesAndAnnounces(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)

	got := h.api.Deduct(context.Background(), deductReq(3, "order-1"))
	if !got.Success {
		t.Fatalf("deduct failed: %+v", got)
	}
	if h.balance(t, UserAccount(1, money.AssetTON)) != 7*oneTON {
		t.Fatalf("balance = %d", h.balance(t, UserAccount(1, money.AssetTON)))
	}
	if h.balance(t, "system:revenue") != 3*oneTON {
		t.Fatalf("revenue = %d", h.balance(t, "system:revenue"))
	}
	if got.NewBalance != 7 {
		t.Fatalf("reported balance = %v, want 7", got.NewBalance)
	}

	// Without this event every client keeps showing the old balance until its
	// Redis entry expires.
	if h.pub.count(legacy.EventWalletUpdated) != 1 {
		t.Fatal("a successful payment must publish wallet.updated")
	}
	if h.pub.count(legacy.PayCompletedSubject("botmanager")) != 1 {
		t.Fatal("the calling service must be told its payment completed")
	}
}

func TestCreditIsSpentBeforeTON(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)

	// Grant 4 TON worth of internal credit, then charge 6.
	if res := h.api.Credit(context.Background(), legacy.CreditRequest{
		Request:   legacy.Request{ServiceID: "ads-bot", ServiceKey: "k", TelegramID: 1},
		AmountTON: 4,
		Ref:       "join_reward:r1:w1",
	}); !res.Success {
		t.Fatalf("credit failed: %+v", res)
	}

	if res := h.api.Deduct(context.Background(), deductReq(6, "order-1")); !res.Success {
		t.Fatalf("deduct failed: %+v", res)
	}
	if got := h.balance(t, UserAccount(1, money.AssetCredit)); got != 0 {
		t.Fatalf("credit = %d, want 0: credit is spent first and to the last unit", got)
	}
	if got := h.balance(t, UserAccount(1, money.AssetTON)); got != 8*oneTON {
		t.Fatalf("TON = %d, want 8: only the 2 the credit could not cover", got)
	}
}

func TestInsufficientFundsGetsCodeTwo(t *testing.T) {
	h := setup(t, allowAll{}, 2*oneTON)

	got := h.api.Deduct(context.Background(), deductReq(5, "order-1"))
	if got.Success {
		t.Fatal("spending more than the balance must fail")
	}
	if got.Code != legacy.ErrCodeInsufficientBalance {
		t.Fatalf("code = %d, want %d: clients detect this by code, not by message",
			got.Code, legacy.ErrCodeInsufficientBalance)
	}
	if h.balance(t, UserAccount(1, money.AssetTON)) != 2*oneTON {
		t.Fatal("a refused payment moved money")
	}
	if h.pub.count(legacy.EventWalletUpdated) != 0 {
		t.Fatal("nothing changed, so nothing should be announced")
	}
}

func TestARetriedDeductChargesOnce(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)
	req := deductReq(3, "order-1")

	first := h.api.Deduct(context.Background(), req)
	second := h.api.Deduct(context.Background(), req)

	if !first.Success || !second.Success {
		t.Fatalf("both calls should succeed: %+v %+v", first, second)
	}
	if got := h.balance(t, UserAccount(1, money.AssetTON)); got != 7*oneTON {
		t.Fatalf("balance = %d, want 7 TON: the retry charged again", got)
	}
}

func TestTwoServicesSendingTheSameRefDoNotCollide(t *testing.T) {
	// botpay keyed on whichever of ref / idempotency_key / reason was set, so
	// two services using the same ref for different work shared a key.
	h := setup(t, allowAll{}, 10*oneTON)

	a := deductReq(2, "monthly")
	a.ServiceID = "botmanager"
	b := deductReq(2, "monthly")
	b.ServiceID = "ads-bot"

	if res := h.api.Deduct(context.Background(), a); !res.Success {
		t.Fatalf("first: %+v", res)
	}
	if res := h.api.Deduct(context.Background(), b); !res.Success {
		t.Fatalf("second: %+v", res)
	}
	if got := h.balance(t, UserAccount(1, money.AssetTON)); got != 6*oneTON {
		t.Fatalf("balance = %d, want 6 TON: two distinct charges must both land", got)
	}
}

func TestADeductWithNothingToKeyOnIsRefused(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)

	req := deductReq(3, "")
	req.IdempotencyKey = ""
	got := h.api.Deduct(context.Background(), req)
	if got.Success {
		t.Fatal("a request that cannot be made idempotent must be refused, not silently accepted")
	}
	if h.balance(t, UserAccount(1, money.AssetTON)) != 10*oneTON {
		t.Fatal("nothing should have moved")
	}
}

func TestANegativeOrAbsurdAmountIsRefused(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)

	for _, amount := range []float64{-5, 0, 1e18} {
		got := h.api.Deduct(context.Background(), deductReq(amount, "order"))
		if got.Success {
			t.Errorf("amount %v must be refused", amount)
		}
	}
	if h.balance(t, UserAccount(1, money.AssetTON)) != 10*oneTON {
		t.Fatal("nothing should have moved")
	}
}

// ── credit ─────────────────────────────────────────────────────────────────

func TestCreditIssuesFromASystemAccountSoTheLedgerStaysBalanced(t *testing.T) {
	h := setup(t, allowAll{}, 0)

	res := h.api.Credit(context.Background(), legacy.CreditRequest{
		Request:   legacy.Request{ServiceID: "ads-bot", ServiceKey: "k", TelegramID: 1},
		AmountTON: 5,
		Ref:       "join_reward:r1:w1",
	})
	if !res.Success {
		t.Fatalf("credit failed: %+v", res)
	}
	if got := h.balance(t, UserAccount(1, money.AssetCredit)); got != 5*oneTON {
		t.Fatalf("user credit = %d", got)
	}
	// The issuance account's balance is exactly how much credit is in
	// circulation — a number nobody could read off botpay's schema.
	if got := h.balance(t, IssuanceAccount); got != -5*oneTON {
		t.Fatalf("issuance = %d, want -5 TON worth", got)
	}
	if err := h.ledger.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
	totals, err := h.ledger.TotalByAsset()
	if err != nil {
		t.Fatal(err)
	}
	for asset, total := range totals {
		if total.Minor() != 0 {
			t.Fatalf("%s totals %d, want 0: credit was created from nothing", asset, total.Minor())
		}
	}
}

func TestCreditWithoutARefIsRefused(t *testing.T) {
	h := setup(t, allowAll{}, 0)
	res := h.api.Credit(context.Background(), legacy.CreditRequest{
		Request:   legacy.Request{ServiceID: "ads-bot", ServiceKey: "k", TelegramID: 1},
		AmountTON: 5,
	})
	if res.Success {
		t.Fatal("without a ref a retried reward would be paid twice")
	}
}

func TestARetriedRewardIsPaidOnce(t *testing.T) {
	h := setup(t, allowAll{}, 0)
	req := legacy.CreditRequest{
		Request:   legacy.Request{ServiceID: "ads-bot", ServiceKey: "k", TelegramID: 1},
		AmountTON: 5,
		Ref:       "join_reward:r1:w1",
	}
	// ads-bot retries a settlement whose reply was lost: lockrental.go:381
	// continues the loop and tries again next sweep.
	h.api.Credit(context.Background(), req)
	h.api.Credit(context.Background(), req)

	if got := h.balance(t, UserAccount(1, money.AssetCredit)); got != 5*oneTON {
		t.Fatalf("credit = %d, want 5 TON worth: the reward was paid twice", got)
	}
}

// ── transfer ───────────────────────────────────────────────────────────────

func TestTransferMovesBetweenUsersAndAnnouncesBoth(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)

	res := h.api.Transfer(context.Background(), legacy.TransferRequest{
		Request:      legacy.Request{ServiceID: "botpay", ServiceKey: "k", TelegramID: 1},
		ToTelegramID: 2,
		AmountTON:    4,
		Description:  "gift",
	})
	if !res.Success {
		t.Fatalf("transfer failed: %+v", res)
	}
	if got := h.balance(t, UserAccount(1, money.AssetTON)); got != 6*oneTON {
		t.Fatalf("sender = %d", got)
	}
	if got := h.balance(t, UserAccount(2, money.AssetTON)); got != 4*oneTON {
		t.Fatalf("recipient = %d", got)
	}
	// Both sides' cached balances have to be invalidated.
	if h.pub.count(legacy.EventWalletUpdated) != 2 {
		t.Fatalf("wallet.updated published %d times, want 2", h.pub.count(legacy.EventWalletUpdated))
	}
}

func TestTransferPreservesTheCreditSplit(t *testing.T) {
	// botpay kept credit and TON separate across a transfer so non-withdrawable
	// credit could not be laundered into withdrawable TON through a second
	// account. The same must hold here.
	h := setup(t, allowAll{}, 10*oneTON)
	h.api.Credit(context.Background(), legacy.CreditRequest{
		Request:   legacy.Request{ServiceID: "ads-bot", ServiceKey: "k", TelegramID: 1},
		AmountTON: 4,
		Ref:       "reward",
	})

	if res := h.api.Transfer(context.Background(), legacy.TransferRequest{
		Request:      legacy.Request{ServiceID: "botpay", ServiceKey: "k", TelegramID: 1},
		ToTelegramID: 2,
		AmountTON:    4,
		Description:  "gift",
	}); !res.Success {
		t.Fatalf("transfer failed: %+v", res)
	}

	// The credit went across as credit, not as TON.
	if got := h.balance(t, UserAccount(2, money.AssetCredit)); got != 4*oneTON {
		t.Fatalf("recipient credit = %d, want the 4 that were credit", got)
	}
	if got := h.balance(t, UserAccount(2, money.AssetTON)); got != 0 {
		t.Fatalf("recipient TON = %d: credit was laundered into withdrawable TON", got)
	}
}

func TestTransferToSelfIsRefused(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)
	res := h.api.Transfer(context.Background(), legacy.TransferRequest{
		Request:      legacy.Request{ServiceID: "botpay", ServiceKey: "k", TelegramID: 1},
		ToTelegramID: 1,
		AmountTON:    1,
	})
	if res.Success {
		t.Fatal("transferring to yourself means nothing")
	}
}

// ── balance ────────────────────────────────────────────────────────────────

func TestBalanceReportsBothAssets(t *testing.T) {
	h := setup(t, allowAll{}, 10*oneTON)
	h.api.Credit(context.Background(), legacy.CreditRequest{
		Request:   legacy.Request{ServiceID: "ads-bot", ServiceKey: "k", TelegramID: 1},
		AmountTON: 3,
		Ref:       "reward",
	})

	got := h.api.Balance(context.Background(),
		legacy.BalanceRequest{Request: legacy.Request{ServiceID: "botmanager", ServiceKey: "k", TelegramID: 1}})
	if got.Error != "" {
		t.Fatalf("balance: %s", got.Error)
	}
	if got.TONBalance != 10 || got.Credit != 3 || got.Total != 13 {
		t.Fatalf("balance = %+v, want 10 TON + 3 credit = 13", got)
	}
	// Holds live in their own accounts now, so nothing is frozen in place.
	if got.Frozen != 0 {
		t.Fatalf("frozen = %v, want 0", got.Frozen)
	}
}

func TestANewUserHasAZeroBalanceNotAnError(t *testing.T) {
	h := setup(t, allowAll{}, 0)
	got := h.api.Balance(context.Background(),
		legacy.BalanceRequest{Request: legacy.Request{ServiceID: "botmanager", ServiceKey: "k", TelegramID: 999}})
	if got.Error != "" {
		t.Fatalf("a user who has never transacted must not be an error: %s", got.Error)
	}
	if got.Total != 0 {
		t.Fatalf("total = %v, want 0", got.Total)
	}
}

func TestAccountsAreOpenedOnFirstUse(t *testing.T) {
	h := setup(t, allowAll{}, 0)

	// User 42 has no accounts. A credit to them must open one rather than fail.
	res := h.api.Credit(context.Background(), legacy.CreditRequest{
		Request:   legacy.Request{ServiceID: "ads-bot", ServiceKey: "k", TelegramID: 42},
		AmountTON: 2,
		Ref:       "welcome",
	})
	if !res.Success {
		t.Fatalf("crediting a new user failed: %+v", res)
	}
	if got := h.balance(t, UserAccount(42, money.AssetCredit)); got != 2*oneTON {
		t.Fatalf("balance = %d", got)
	}
}
