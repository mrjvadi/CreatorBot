package walletapi

import (
	"errors"
	"fmt"
	"testing"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/store"
)

// classify is what decides whether a caller can tell a buyer "you don't have
// enough" or has to say "something went wrong". Getting it wrong is not a
// cosmetic failure: a purchase saga that reads insufficient funds as an
// internal error will retry it forever, and one that reads an internal error as
// insufficient funds will tell a paying customer they are broke.

func faultOf(t *testing.T, err error) Fault {
	t.Helper()
	var f Fault
	if !errors.As(classify(err), &f) {
		t.Fatalf("classify(%v) did not produce a Fault", err)
	}
	return f
}

func TestEveryRefusalCarriesTheReasonItsCallerNeeds(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantCode   string
		wantReason string
	}{
		{
			"a balance that cannot cover the price",
			fmt.Errorf("posting: %w", store.ErrInsufficientFunds),
			CodeFailedPrecondition, walletv1.ReasonInsufficientFunds,
		},
		{
			"a hold that was already settled",
			fmt.Errorf("capturing: %w", store.ErrHoldSettled),
			CodeFailedPrecondition, walletv1.ReasonHoldSettled,
		},
		{
			"a hold that does not exist",
			fmt.Errorf("releasing: %w", store.ErrHoldNotFound),
			CodeNotFound, walletv1.ReasonHoldNotFound,
		},
		{
			"a key reused for different work",
			fmt.Errorf("posting: %w", store.ErrConflict),
			CodeConflict, walletv1.ReasonKeyReused,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := faultOf(t, c.err)
			if f.Code != c.wantCode {
				t.Errorf("code = %q, want %q", f.Code, c.wantCode)
			}
			if f.Reason != c.wantReason {
				t.Errorf("reason = %q, want %q", f.Reason, c.wantReason)
			}
		})
	}
}

func TestTwoRefusalsSharingACodeAreStillDistinguishable(t *testing.T) {
	// This is the reason the reason exists. Both are CodeFailedPrecondition,
	// and a caller has to do completely different things about them.
	broke := faultOf(t, store.ErrInsufficientFunds)
	settled := faultOf(t, store.ErrHoldSettled)

	if broke.Code != settled.Code {
		t.Fatal("premise wrong: these were chosen because they share a code")
	}
	if broke.Reason == settled.Reason {
		t.Fatal("the reason must tell them apart")
	}
}

func TestAnUnrecognisedFailureIsInternalAndSaysNothingElse(t *testing.T) {
	// Whoever asked does not need to know which query failed, and an
	// unauthorized caller especially should not be told why (G-35). The
	// absence of a reason is the honest answer: there is nothing stable to say
	// about a failure the wallet did not expect.
	f := faultOf(t, errors.New("pq: connection reset by peer on table ledger_entries"))
	if f.Code != CodeInternal {
		t.Errorf("code = %q, want internal", f.Code)
	}
	if f.Reason != "" {
		t.Errorf("an unexpected failure must not claim a reason, got %q", f.Reason)
	}
}

func TestAFaultPassesThroughUnchanged(t *testing.T) {
	// A handler that has already decided what this is must not have that
	// decision overwritten by a later classify.
	in := because(CodeUnauthenticated, "", "caller %q is not authorized", "someone")
	var f Fault
	if !errors.As(classify(in), &f) {
		t.Fatal("not a Fault")
	}
	if f.Code != CodeUnauthenticated {
		t.Errorf("code = %q", f.Code)
	}
}

func TestNilStaysNil(t *testing.T) {
	if err := classify(nil); err != nil {
		t.Fatalf("classify(nil) = %v", err)
	}
}

func TestTheErrorStringNamesTheReasonWhenThereIsOne(t *testing.T) {
	// Not for matching on — for the operator reading a log line and wanting to
	// know which precondition failed without opening the code.
	with := Fault{Code: CodeFailedPrecondition, Reason: walletv1.ReasonInsufficientFunds, Message: "short by 2 TON"}
	if got := with.Error(); got != "failed_precondition (insufficient_funds): short by 2 TON" {
		t.Errorf("got %q", got)
	}
	without := Fault{Code: CodeInternal, Message: "internal error"}
	if got := without.Error(); got != "internal: internal error" {
		t.Errorf("got %q", got)
	}
}
