package walletapi

import (
	"context"
	"errors"
	"testing"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/money"
)

type allowAll struct{}

func (allowAll) Authorize(context.Context, string, string, int64) bool { return true }

func caller(id string) walletv1.Caller { return walletv1.Caller{ServiceID: id, ServiceKey: "k"} }

func one() moneyv1.Positive { return moneyv1.MustPositive(moneyv1.AssetTON, 1) }

func denied(t *testing.T, err error, what string) {
	t.Helper()
	var f Fault
	if !errors.As(err, &f) || f.Code != CodePermissionDenied || f.Reason != ReasonDebitNotAllowed {
		t.Fatalf("%s: got %v, want permission_denied / %s", what, err, ReasonDebitNotAllowed)
	}
}

// A refused request is refused before the API touches the ledger: the API here
// has no store and no payer at all, so reaching either would panic.
func TestADebitTheServiceHasNoRuleForIsRefusedBeforeAnythingHappens(t *testing.T) {
	api := New(nil, nil, allowAll{}, nil, nil)
	ctx := context.Background()
	treasury := walletv1.Party{Kind: "system", ID: "treasury"}
	user := walletv1.Party{Kind: "user", ID: "900"}

	// ads cannot mint from the treasury; an unknown service cannot take from a user.
	_, err := api.Transfer(ctx, walletv1.TransferRequest{Caller: caller("ads"), IdempotencyKey: "k", From: treasury, To: user, Amount: one(), Reason: "topup"})
	denied(t, err, "ads transfer from the treasury")
	_, err = api.Transfer(ctx, walletv1.TransferRequest{Caller: caller("panel"), IdempotencyKey: "k", From: user, To: treasury, Amount: one(), Reason: "x"})
	denied(t, err, "panel transfer from a user")
	_, err = api.Transfer(ctx, walletv1.TransferRequest{Caller: caller("bot_1"), IdempotencyKey: "k", From: user, To: treasury, Amount: one(), Reason: "x"})
	denied(t, err, "a bot instance transfer from a user")
	_, err = api.Pay(ctx, walletv1.PayRequest{Caller: caller("ads"), IdempotencyKey: "k", Payer: treasury, Payee: user, Price: one(), Reason: "x"})
	denied(t, err, "ads pay from the treasury")
	_, err = api.Hold(ctx, walletv1.HoldRequest{Caller: caller("ads"), IdempotencyKey: "k", HoldID: "h", Party: treasury, Amount: one(), Reason: "x"})
	denied(t, err, "ads hold on the treasury")
	_, err = api.Hold(ctx, walletv1.HoldRequest{Caller: caller("ads"), IdempotencyKey: "k", HoldID: "h", Party: walletv1.Party{Kind: "system", ID: "revenue"}, Amount: one(), Reason: "x"})
	denied(t, err, "ads hold on revenue")
}

func TestAnExplicitPolicyReplacesTheBuiltInOne(t *testing.T) {
	api := New(nil, nil, allowAll{}, nil, nil).WithDebitPolicy(nil)
	_, err := api.Transfer(context.Background(), walletv1.TransferRequest{Caller: caller("creator"), IdempotencyKey: "k",
		From: walletv1.Party{Kind: "user", ID: "1"}, To: walletv1.Party{Kind: "user", ID: "2"}, Amount: one(), Reason: "x"})
	denied(t, err, "nil policy")
}

func TestAnExternalPartyIsOnlyEverASource(t *testing.T) {
	api := New(nil, nil, allowAll{}, nil, nil)
	ctx := context.Background()
	chain := walletv1.Party{Kind: "external", ID: "ton"}
	user := walletv1.Party{Kind: "user", ID: "900"}
	refused := func(err error, what string) {
		t.Helper()
		var f Fault
		if !errors.As(err, &f) || f.Code != CodeInvalidArgument || f.Reason != ReasonExternalParty {
			t.Fatalf("%s: got %v, want invalid_argument / %s", what, err, ReasonExternalParty)
		}
	}
	_, err := api.Transfer(ctx, walletv1.TransferRequest{Caller: caller("creator"), IdempotencyKey: "k", From: user, To: chain, Amount: one(), Reason: "x"})
	refused(err, "a transfer to the outside world")
	_, err = api.Pay(ctx, walletv1.PayRequest{Caller: caller("creator"), IdempotencyKey: "k", Payer: chain, Payee: user, Price: one(), Reason: "x"})
	refused(err, "pay from the outside world")
	_, err = api.Hold(ctx, walletv1.HoldRequest{Caller: caller("creator"), IdempotencyKey: "k", HoldID: "h", Party: chain, Amount: one(), Reason: "x"})
	refused(err, "a hold on the outside world")
	_, err = api.Capture(ctx, walletv1.CaptureRequest{Caller: caller("creator"), IdempotencyKey: "k", HoldID: "h", Destination: chain, Amount: one()})
	refused(err, "a capture into the outside world")
}

func TestExternalTonIsTheAccountChainTon(t *testing.T) {
	for _, c := range []struct {
		p     walletv1.Party
		asset moneyv1.Asset
		want  string
	}{
		{walletv1.Party{Kind: "external", ID: "ton"}, moneyv1.AssetTON, "chain:ton"},
		{walletv1.Party{Kind: "external", ID: "ton"}, moneyv1.AssetCredit, "external:ton:CREDIT"},
		{walletv1.Party{Kind: "system", ID: "treasury"}, moneyv1.AssetTON, "system:treasury:TON"},
		{walletv1.Party{Kind: "user", ID: "9"}, moneyv1.AssetTON, "user:9:TON"},
	} {
		if got := string(AccountFor(c.p, money.Asset(c.asset))); got != c.want {
			t.Errorf("AccountFor(%v, %s) = %s, want %s", c.p, c.asset, got, c.want)
		}
	}
}
