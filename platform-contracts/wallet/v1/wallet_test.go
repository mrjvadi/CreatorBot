package walletv1

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

func caller() Caller       { return Caller{ServiceID: "creator", ServiceKey: "deadbeef"} }
func user(id string) Party { return Party{Kind: PartyUser, ID: id} }

func ton(v int64) moneyv1.Positive { return moneyv1.MustPositive(moneyv1.AssetTON, v) }

func validTransfer() TransferRequest {
	return TransferRequest{
		Caller:         caller(),
		IdempotencyKey: "purchase:pur_1:hold",
		From:           user("1"),
		To:             Party{Kind: PartySystem, ID: "revenue"},
		Amount:         ton(5_000_000_000),
		Reason:         "purchase",
	}
}

func TestValidTransferPasses(t *testing.T) {
	if err := validTransfer().Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestEveryCommandRequiresAnIdempotencyKey(t *testing.T) {
	// Without one, a retried request charges twice. Making it a validation
	// error rather than a convention means a caller cannot forget.
	transfer := validTransfer()
	transfer.IdempotencyKey = ""
	if err := transfer.Validate(); err == nil {
		t.Error("a transfer without an idempotency key must be refused")
	}

	pay := PayRequest{Caller: caller(), Payer: user("1"),
		Payee: Party{Kind: PartySystem, ID: "revenue"}, Price: ton(1), Reason: "x"}
	if err := pay.Validate(); err == nil {
		t.Error("a payment without an idempotency key must be refused")
	}

	hold := HoldRequest{Caller: caller(), HoldID: "h", Party: user("1"), Amount: ton(1), Reason: "x"}
	if err := hold.Validate(); err == nil {
		t.Error("a hold without an idempotency key must be refused")
	}

	capture := CaptureRequest{Caller: caller(), HoldID: "h",
		Destination: Party{Kind: PartySystem, ID: "revenue"}, Amount: ton(1)}
	if err := capture.Validate(); err == nil {
		t.Error("a capture without an idempotency key must be refused")
	}

	release := ReleaseRequest{Caller: caller(), HoldID: "h"}
	if err := release.Validate(); err == nil {
		t.Error("a release without an idempotency key must be refused")
	}
}

func TestCallerMustIdentifyItself(t *testing.T) {
	// Until NATS has per-subject authorization, this key is the only thing
	// between a NATS client and the ability to mint balances.
	for _, c := range []Caller{
		{},
		{ServiceID: "creator"},
		{ServiceKey: "deadbeef"},
		{ServiceID: "cre ator", ServiceKey: "deadbeef"},
	} {
		r := validTransfer()
		r.Caller = c
		if err := r.Validate(); err == nil {
			t.Errorf("caller %+v must be refused", c)
		}
	}
}

func TestPartyMustBeAddressable(t *testing.T) {
	for _, p := range []Party{
		{},
		{Kind: PartyUser},
		{ID: "1"},
		{Kind: "wizard", ID: "1"},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("party %+v must be refused", p)
		}
	}
	if err := user("1").Validate(); err != nil {
		t.Fatalf("a user party must validate: %v", err)
	}
}

func TestTransferToSelfIsRefused(t *testing.T) {
	r := validTransfer()
	r.To = r.From
	if err := r.Validate(); err == nil {
		t.Fatal("moving value from a party to itself means nothing")
	}
}

func TestReasonIsRequired(t *testing.T) {
	r := validTransfer()
	r.Reason = ""
	if err := r.Validate(); err == nil {
		t.Fatal("an unlabelled movement cannot be explained to anyone later")
	}
}

func TestAnUninitialisedAmountIsRefused(t *testing.T) {
	r := validTransfer()
	r.Amount = moneyv1.Positive{}
	if err := r.Validate(); err == nil {
		t.Fatal("a declared-but-never-constructed amount must be refused")
	}
}

// ── the wire ───────────────────────────────────────────────────────────────

func TestRequestSurvivesTheWire(t *testing.T) {
	in := validTransfer()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var out TransferRequest
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("a decoded request must still validate: %v", err)
	}
	if out.Amount.Minor() != in.Amount.Minor() || out.IdempotencyKey != in.IdempotencyKey {
		t.Fatalf("round trip changed the request: %+v", out)
	}
}

func TestANegativeAmountCannotArriveOverTheWire(t *testing.T) {
	// The last line of defence: even a hand-crafted message cannot put a
	// negative amount into a request, because Positive refuses to decode one.
	raw := `{
		"caller":{"service_id":"creator","service_key":"deadbeef"},
		"idempotency_key":"k",
		"from":{"kind":"user","id":"1"},
		"to":{"kind":"system","id":"revenue"},
		"amount":{"asset":"TON","minor":"-5000000000"},
		"reason":"purchase"
	}`
	var r TransferRequest
	if err := json.Unmarshal([]byte(raw), &r); err == nil {
		t.Fatal("a negative amount must not decode into a request")
	}

	zero := strings.Replace(raw, `"-5000000000"`, `"0"`, 1)
	if err := json.Unmarshal([]byte(zero), &r); err == nil {
		t.Fatal("a zero amount must not decode into a request either")
	}
}

func TestSubjectsFollowTheConvention(t *testing.T) {
	// svc.v1.<service>.<endpoint> — G-12. A drifting subject name is a silent
	// routing failure, so the shape is worth asserting.
	for _, s := range []string{SubjBalance, SubjTransfer, SubjPay, SubjHold, SubjCapture, SubjRelease} {
		parts := strings.Split(s, ".")
		if len(parts) != 4 || parts[0] != "svc" || parts[1] != "v1" || parts[2] != Service {
			t.Errorf("subject %q does not follow svc.v1.%s.<endpoint>", s, Service)
		}
	}
	// An event is a fact in the past tense, versioned at the end.
	for _, e := range []string{EventBalanceChanged, EventHoldSettled} {
		if !strings.HasPrefix(e, "event.wallet.") || !strings.HasSuffix(e, ".v1") {
			t.Errorf("event %q does not follow event.wallet.<entity>.<past>.v1", e)
		}
	}
}

func TestBalanceReplySeparatesSpendableFromWithdrawable(t *testing.T) {
	// botpay reported one "total" that added TON and internal credit, so
	// nothing downstream could tell how much could actually be cashed out.
	reply := BalanceReply{
		PerAsset: []moneyv1.Amount{
			moneyv1.MustNew(moneyv1.AssetTON, 10_000_000_000),
			moneyv1.MustNew(moneyv1.AssetCredit, 3_000_000_000),
		},
		Spendable:    moneyv1.MustNew(moneyv1.AssetTON, 13_000_000_000),
		Withdrawable: moneyv1.MustNew(moneyv1.AssetTON, 10_000_000_000),
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var out BalanceReply
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Spendable.Minor() == out.Withdrawable.Minor() {
		t.Fatal("the two must be able to differ, or the distinction is lost")
	}
	if len(out.PerAsset) != 2 {
		t.Fatalf("per-asset balances = %d, want 2", len(out.PerAsset))
	}
}

func TestOverlongIdempotencyKeyIsRefused(t *testing.T) {
	r := validTransfer()
	r.IdempotencyKey = strings.Repeat("k", 201)
	if err := r.Validate(); err == nil {
		t.Fatal("an unbounded key would let a caller fill the index")
	}
}

func TestEveryReasonIsDistinct(t *testing.T) {
	// These exist so a caller can tell apart refusals that share a code.
	// Two with the same string would silently collapse two different outcomes
	// into one branch.
	seen := map[string]bool{}
	for _, r := range []string{
		ReasonInsufficientFunds, ReasonHoldSettled, ReasonHoldNotFound,
		ReasonAssetDisabled, ReasonNotWithdrawable, ReasonKeyReused,
	} {
		if r == "" {
			t.Fatal("a reason cannot be empty: an absent reason already means 'none given'")
		}
		if seen[r] {
			t.Fatalf("reason %q is used twice", r)
		}
		seen[r] = true
	}
}

// ── statement, P2P, withdrawals ───────────────────────────────────────────

func TestEveryWalletSubjectFollowsTheConventionAndIsUnique(t *testing.T) {
	subjects := []string{
		SubjBalance, SubjTransfer, SubjPay, SubjHold, SubjCapture, SubjRelease,
		SubjStatement, SubjP2P, SubjLimits, SubjTonQuote, SubjNoticesClaim, SubjNoticesAck, SubjWithdrawRequest, SubjWithdrawals, SubjWithdrawCancel,
		SubjAdminWithdrawals, SubjAdminWithdrawClaim, SubjAdminWithdrawDecide, SubjAdminWithdrawTotals,
	}
	seen := map[string]bool{}
	for _, s := range subjects {
		if !strings.HasPrefix(s, "svc.v1.wallet.") {
			t.Errorf("%q does not follow svc.v1.wallet.<endpoint>", s)
		}
		if seen[s] {
			t.Errorf("%q is declared twice", s)
		}
		seen[s] = true
	}
}

func TestOnlyTheAdminSubjectsCarryAdminInTheirName(t *testing.T) {
	// The NATS role tests rely on this: "no bot role holds an admin subject"
	// is checkable only if admin subjects are recognisable by name.
	for _, s := range []string{SubjAdminWithdrawals, SubjAdminWithdrawClaim, SubjAdminWithdrawDecide, SubjAdminWithdrawTotals} {
		if !strings.Contains(s, ".admin.") {
			t.Errorf("%q is an admin subject without .admin. in its name", s)
		}
	}
	for _, s := range []string{SubjBalance, SubjTransfer, SubjPay, SubjHold, SubjCapture, SubjRelease,
		SubjStatement, SubjP2P, SubjLimits, SubjTonQuote, SubjNoticesClaim, SubjNoticesAck, SubjWithdrawRequest, SubjWithdrawals, SubjWithdrawCancel} {
		if strings.Contains(s, ".admin.") {
			t.Errorf("%q must not look like an admin subject", s)
		}
	}
}

func TestReasonCodesAreStableSnakeCaseAndDistinct(t *testing.T) {
	reasons := map[string]string{
		"insufficient_funds": ReasonInsufficientFunds, "hold_settled": ReasonHoldSettled,
		"hold_not_found": ReasonHoldNotFound, "asset_disabled": ReasonAssetDisabled,
		"not_withdrawable": ReasonNotWithdrawable, "key_reused": ReasonKeyReused,
		"recipient_unknown": ReasonRecipientUnknown, "self_transfer": ReasonSelfTransfer,
		"daily_cap_exceeded": ReasonDailyCapExceeded, "p2p_over_limit": ReasonP2POverLimit,
		"unsupported_asset": ReasonUnsupportedAsset, "withdraw_below_min": ReasonWithdrawBelowMin,
		"bad_address": ReasonBadAddress, "bad_memo": ReasonBadMemo, "bad_tx_hash": ReasonBadTxHash,
		"duplicate_tx_hash": ReasonDuplicateTxHash, "withdraw_pending_limit": ReasonWithdrawPendingLimit,
		"not_cancellable": ReasonNotCancellable, "already_decided": ReasonAlreadyDecided,
		"withdrawal_not_found": ReasonWithdrawalNotFound, "not_claimed": ReasonNotClaimed, "service_not_allowed": ReasonServiceNotAllowed, "notice_not_found": ReasonNoticeNotFound,
	}
	seen := map[string]bool{}
	for want, got := range reasons {
		// The strings are a wire contract: changing one breaks every caller
		// that matches on it, so each is pinned literally here.
		if got != want {
			t.Errorf("reason %q changed to %q", want, got)
		}
		if seen[got] {
			t.Errorf("reason %q is declared twice", got)
		}
		seen[got] = true
	}
}

func validP2P() P2PRequest {
	return P2PRequest{Caller: Caller{ServiceID: "walletbot", ServiceKey: "k"}, IdempotencyKey: "p2p:tg:1:9001",
		FromTelegramID: 1, ToTelegramID: 2, Asset: moneyv1.AssetTON, Amount: ton(1)}
}

func TestP2PRequestValidation(t *testing.T) {
	if err := validP2P().Validate(); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	bad := map[string]func(*P2PRequest){
		"no key":             func(r *P2PRequest) { r.IdempotencyKey = "" },
		"no caller":          func(r *P2PRequest) { r.Caller = Caller{} },
		"zero sender":        func(r *P2PRequest) { r.FromTelegramID = 0 },
		"negative recipient": func(r *P2PRequest) { r.ToTelegramID = -5 },
		"zero amount":        func(r *P2PRequest) { r.Amount = moneyv1.Positive{} },
		"no asset":           func(r *P2PRequest) { r.Asset = "" },
		"asset mismatch":     func(r *P2PRequest) { r.Asset = moneyv1.AssetCredit },
	}
	for name, mutate := range bad {
		r := validP2P()
		mutate(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAP2PRequestSurvivesTheWire(t *testing.T) {
	raw, err := json.Marshal(validP2P())
	if err != nil {
		t.Fatal(err)
	}
	var back P2PRequest
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if err := back.Validate(); err != nil || back.Amount.Minor() != 1 || back.FromTelegramID != 1 {
		t.Fatalf("%+v %v", back, err)
	}
	// A negative or zero amount cannot be decoded into a Positive at all.
	var neg P2PRequest
	if err := json.Unmarshal([]byte(`{"amount":{"asset":"TON","minor":-5}}`), &neg); err == nil && neg.Validate() == nil {
		t.Error("a negative amount decoded into a valid request")
	}
}

func validWithdraw() WithdrawRequest {
	return WithdrawRequest{Caller: Caller{ServiceID: "walletbot", ServiceKey: "k"}, IdempotencyKey: "wd:1:77",
		TelegramID: 1, Amount: ton(2_000_000_000), Address: "EQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAM9c"}
}

func TestWithdrawRequestValidation(t *testing.T) {
	if err := validWithdraw().Validate(); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	bad := map[string]func(*WithdrawRequest){
		"no key":        func(r *WithdrawRequest) { r.IdempotencyKey = "" },
		"no user":       func(r *WithdrawRequest) { r.TelegramID = 0 },
		"zero amount":   func(r *WithdrawRequest) { r.Amount = moneyv1.Positive{} },
		"no address":    func(r *WithdrawRequest) { r.Address = "" },
		"huge address":  func(r *WithdrawRequest) { r.Address = strings.Repeat("A", MaxAddressChars+1) },
		"memo too long": func(r *WithdrawRequest) { r.Memo = strings.Repeat("m", MaxMemoBytes+1) },
	}
	for name, mutate := range bad {
		r := validWithdraw()
		mutate(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The memo limit is in bytes: 61 two-byte characters are 122 bytes.
	r := validWithdraw()
	r.Memo = strings.Repeat("é", 61)
	if err := r.Validate(); err == nil {
		t.Error("a memo of 122 bytes was accepted")
	}
	r.Memo = strings.Repeat("m", MaxMemoBytes)
	if err := r.Validate(); err != nil {
		t.Errorf("a memo of exactly %d bytes was refused: %v", MaxMemoBytes, err)
	}
}

func TestDecideNeedsAHashToApproveAndAReasonToReject(t *testing.T) {
	base := AdminWithdrawDecideRequest{Caller: Caller{ServiceID: "panel", ServiceKey: "k"},
		IdempotencyKey: "decide:5", ID: 5, DecidedBy: "operator"}

	ok := base
	ok.Decision, ok.TxHash = DecisionApprove, "ab12"
	if err := ok.Validate(); err != nil {
		t.Errorf("approve with a hash refused: %v", err)
	}
	rej := base
	rej.Decision, rej.Reason = DecisionReject, "address is a smart contract"
	if err := rej.Validate(); err != nil {
		t.Errorf("reject with a reason refused: %v", err)
	}

	for name, mutate := range map[string]func(*AdminWithdrawDecideRequest){
		"approve without a hash":  func(r *AdminWithdrawDecideRequest) { r.Decision, r.TxHash = DecisionApprove, "  " },
		"reject without a reason": func(r *AdminWithdrawDecideRequest) { r.Decision, r.Reason = DecisionReject, "" },
		"unknown decision":        func(r *AdminWithdrawDecideRequest) { r.Decision = "maybe" },
		"no decider":              func(r *AdminWithdrawDecideRequest) { r.Decision, r.TxHash, r.DecidedBy = DecisionApprove, "h", "" },
		"no key":                  func(r *AdminWithdrawDecideRequest) { r.Decision, r.TxHash, r.IdempotencyKey = DecisionApprove, "h", "" },
		"bad id":                  func(r *AdminWithdrawDecideRequest) { r.Decision, r.TxHash, r.ID = DecisionApprove, "h", 0 },
		"hash too long": func(r *AdminWithdrawDecideRequest) {
			r.Decision, r.TxHash = DecisionApprove, strings.Repeat("a", MaxTxHashChars+1)
		},
		"reason too long": func(r *AdminWithdrawDecideRequest) {
			r.Decision, r.Reason = DecisionReject, strings.Repeat("r", MaxReasonChars+1)
		},
	} {
		r := base
		mutate(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPagedRequestsRefuseNonsense(t *testing.T) {
	c := Caller{ServiceID: "panel", ServiceKey: "k"}
	if err := (StatementRequest{Caller: c, TelegramID: 1, Limit: StatementMaxLimit}).Validate(); err != nil {
		t.Errorf("max page refused: %v", err)
	}
	for name, err := range map[string]error{
		"statement over the page limit": StatementRequest{Caller: c, TelegramID: 1, Limit: StatementMaxLimit + 1}.Validate(),
		"statement negative cursor":     StatementRequest{Caller: c, TelegramID: 1, Before: -1}.Validate(),
		"statement without a user":      StatementRequest{Caller: c}.Validate(),
		"withdrawals without a user":    WithdrawalsRequest{Caller: c}.Validate(),
		"admin list unknown status":     AdminWithdrawalsRequest{Caller: c, Status: "weird"}.Validate(),
		"cancel without an id":          WithdrawCancelRequest{Caller: c, IdempotencyKey: "k", TelegramID: 1}.Validate(),
		"cancel without a key":          WithdrawCancelRequest{Caller: c, TelegramID: 1, ID: 1}.Validate(),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, s := range []string{"", WithdrawPending, WithdrawProcessing, WithdrawSent, WithdrawRejected, WithdrawCancelled} {
		if err := (AdminWithdrawalsRequest{Caller: c, Status: s}).Validate(); err != nil {
			t.Errorf("status %q refused: %v", s, err)
		}
	}
}

func TestAWithdrawalSurvivesTheWire(t *testing.T) {
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	in := WithdrawReply{Withdrawal: Withdrawal{
		ID: 7, TelegramID: 1, Status: WithdrawSent,
		Amount: moneyv1.MustNew(moneyv1.AssetTON, 2_000_000_000), Fee: moneyv1.MustNew(moneyv1.AssetTON, 50_000_000),
		Payout:  moneyv1.MustNew(moneyv1.AssetTON, 1_950_000_000),
		Address: "x", TxHash: "abc", DecidedBy: "op", DecidedAt: &now, CreatedAt: now,
	}, Replayed: true}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out WithdrawReply
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	w := out.Withdrawal
	if w.ID != 7 || w.Payout.Minor() != 1_950_000_000 || w.Fee.Minor() != 50_000_000 || w.TxHash != "abc" || !out.Replayed ||
		w.DecidedAt == nil || !w.DecidedAt.Equal(now) {
		t.Fatalf("%+v", out)
	}
}

func TestClaimNeedsAnOperatorAndAKey(t *testing.T) {
	ok := AdminWithdrawClaimRequest{Caller: Caller{ServiceID: "panel", ServiceKey: "k"}, IdempotencyKey: "claim:5", ID: 5, ClaimedBy: "operator"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*AdminWithdrawClaimRequest){
		"no key":      func(r *AdminWithdrawClaimRequest) { r.IdempotencyKey = "" },
		"no id":       func(r *AdminWithdrawClaimRequest) { r.ID = 0 },
		"no operator": func(r *AdminWithdrawClaimRequest) { r.ClaimedBy = "  " },
		"no caller":   func(r *AdminWithdrawClaimRequest) { r.Caller = Caller{} },
	} {
		r := ok
		mutate(&r)
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAClaimedWithdrawalSurvivesTheWire(t *testing.T) {
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	raw, _ := json.Marshal(Withdrawal{ID: 1, Status: WithdrawProcessing, ClaimedBy: "op", ClaimedAt: &now,
		Amount: moneyv1.MustNew(moneyv1.AssetTON, 1), Fee: moneyv1.MustNew(moneyv1.AssetTON, 0), Payout: moneyv1.MustNew(moneyv1.AssetTON, 1)})
	var back Withdrawal
	if err := json.Unmarshal(raw, &back); err != nil || back.ClaimedBy != "op" || back.ClaimedAt == nil || !back.ClaimedAt.Equal(now) || back.Status != "processing" {
		t.Fatalf("%+v %v", back, err)
	}
}

func TestLimitsRequestValidationAndWire(t *testing.T) {
	c := Caller{ServiceID: "walletbot", ServiceKey: "k"}
	if err := (LimitsRequest{Caller: c}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (LimitsRequest{Caller: c, TelegramID: 5}).Validate(); err != nil {
		t.Fatal(err)
	}
	if (LimitsRequest{Caller: c, TelegramID: -1}).Validate() == nil {
		t.Error("negative telegram_id accepted")
	}
	if (LimitsRequest{}).Validate() == nil {
		t.Error("anonymous caller accepted")
	}
	rem := moneyv1.MustNew(moneyv1.AssetTON, 3_000_000_000)
	in := LimitsReply{
		WithdrawMin: moneyv1.MustNew(moneyv1.AssetTON, 1e9), WithdrawFee: moneyv1.MustNew(moneyv1.AssetTON, 5e7),
		WithdrawMaxPending: 1, P2PMaxPerTransfer: moneyv1.MustNew(moneyv1.AssetTON, 2e9),
		P2PDailyCap: moneyv1.MustNew(moneyv1.AssetTON, 5e9), P2PDailyRemaining: &rem,
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out LimitsReply
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.WithdrawFee.Minor() != 5e7 || out.P2PDailyRemaining == nil || out.P2PDailyRemaining.Minor() != 3e9 || out.WithdrawMaxPending != 1 {
		t.Fatalf("%s -> %+v", b, out)
	}
	for _, key := range []string{`"withdraw_min"`, `"withdraw_fee"`, `"withdraw_max_pending"`, `"p2p_max_per_transfer"`, `"p2p_daily_cap"`, `"p2p_daily_remaining"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire name %s changed: %s", key, b)
		}
	}
	in.P2PDailyRemaining = nil
	b, _ = json.Marshal(in)
	if strings.Contains(string(b), "p2p_daily_remaining") {
		t.Errorf("remaining must be omitted when not asked for: %s", b)
	}
}

func TestNoticesClaimAndAckValidation(t *testing.T) {
	c := Caller{ServiceID: "walletbot", ServiceKey: "k"}
	for _, n := range []int{0, 1, NoticesMaxClaim} {
		if err := (NoticesClaimRequest{Caller: c, Limit: n}).Validate(); err != nil {
			t.Errorf("limit %d: %v", n, err)
		}
	}
	for _, n := range []int{-1, NoticesMaxClaim + 1} {
		if (NoticesClaimRequest{Caller: c, Limit: n}).Validate() == nil {
			t.Errorf("limit %d accepted", n)
		}
	}
	if (NoticesClaimRequest{}).Validate() == nil || (NoticeAckRequest{ID: 1, Outcome: OutcomeDelivered}).Validate() == nil {
		t.Error("anonymous caller accepted")
	}
	for _, o := range []string{OutcomeDelivered, OutcomeRetry, OutcomeDead} {
		if err := (NoticeAckRequest{Caller: c, ID: 1, Outcome: o}).Validate(); err != nil {
			t.Errorf("%s: %v", o, err)
		}
	}
	for _, bad := range []NoticeAckRequest{{Caller: c, ID: 0, Outcome: OutcomeDelivered}, {Caller: c, ID: 1, Outcome: "done"}, {Caller: c, ID: 1}} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestANoticeSurvivesTheWire(t *testing.T) {
	in := NoticesClaimReply{Items: []Notice{{ID: 7, TelegramID: 55, Kind: NoticeWithdrawSent, Attempts: 2, Payload: NoticePayload{
		WithdrawalID: 12, Amount: moneyv1.MustNew(moneyv1.AssetTON, 2e9), Fee: moneyv1.MustNew(moneyv1.AssetTON, 5e7),
		Payout: moneyv1.MustNew(moneyv1.AssetTON, 1_950_000_000), TxHash: "ab12"}}}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out NoticesClaimReply
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	g := out.Items[0]
	if g.ID != 7 || g.TelegramID != 55 || g.Kind != "withdraw_sent" || g.Attempts != 2 || g.Payload.WithdrawalID != 12 ||
		g.Payload.Payout.Minor() != 1_950_000_000 || g.Payload.TxHash != "ab12" {
		t.Fatalf("%s -> %+v", b, g)
	}
	for _, key := range []string{`"items"`, `"telegram_id"`, `"kind"`, `"payload"`, `"attempts"`, `"withdrawal_id"`, `"payout"`, `"tx_hash"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire name %s changed: %s", key, b)
		}
	}
	if NoticeWithdrawSent != "withdraw_sent" || NoticeWithdrawRejected != "withdraw_rejected" ||
		OutcomeDelivered != "delivered" || OutcomeRetry != "retry" || OutcomeDead != "dead" {
		t.Error("a notice constant changed: they are wire values")
	}
}
