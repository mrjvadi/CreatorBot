package walletapi

import (
	"testing"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/auth"
)

// The AI service's money path under the built-in policy: hold, capture what was
// used into revenue, the rest back to the user; a repeat of either changes
// nothing.
func TestAigateHoldsAndCapturesPartOfAUsersMoney(t *testing.T) {
	r := newRig(t)
	r.api.WithDebitPolicy(auth.DefaultDebitPolicy())
	r.user(7, oneTON)
	c := caller("aigate")
	user := walletv1.Party{Kind: walletv1.PartyUser, ID: "7"}
	hold := walletv1.HoldRequest{Caller: c, IdempotencyKey: "ai-1:hold", HoldID: "ai-1", Party: user,
		Amount: ton(oneTON / 10), Reason: "ai usage"}
	capture := walletv1.CaptureRequest{Caller: c, IdempotencyKey: "ai-1:capture", HoldID: "ai-1",
		Destination: walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"}, Amount: ton(225_000)}
	for range 2 {
		if _, err := r.api.Hold(r.ctx, hold); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := r.api.Capture(r.ctx, capture); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.bal("user:7:TON"); got != oneTON-225_000 {
		t.Fatalf("user %d", got)
	}
	if got := r.bal("system:revenue:TON"); got != 225_000 {
		t.Fatalf("revenue %d", got)
	}
	r.books()

	broke := hold
	broke.HoldID, broke.IdempotencyKey, broke.Amount = "ai-2", "ai-2:hold", ton(2*oneTON)
	_, err := r.api.Hold(r.ctx, broke)
	reasonOf(t, err, CodeFailedPrecondition, walletv1.ReasonInsufficientFunds)
	_, err = r.api.Release(r.ctx, walletv1.ReleaseRequest{Caller: c, IdempotencyKey: "ai-2:release", HoldID: "ai-2"})
	reasonOf(t, err, CodeNotFound, walletv1.ReasonHoldNotFound)
}
