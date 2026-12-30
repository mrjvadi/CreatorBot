package ledger

import (
	"testing"

	"github.com/mrjvadi/wallet/internal/money"
)

func holdFixture(t *testing.T) (*Ledger, *Holds) {
	t.Helper()
	l := fixture(t)
	return l, NewHolds(l)
}

func TestHeldFundsLeaveTheSpendableBalance(t *testing.T) {
	l, holds := holdFixture(t)

	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(4_000_000_000), at); err != nil {
		t.Fatalf("Place: %v", err)
	}

	if got := mustBalance(t, l, "user:1"); got != 6_000_000_000 {
		t.Fatalf("spendable balance = %d, want 6 TON", got)
	}
	if got := mustBalance(t, l, "hold:1"); got != 4_000_000_000 {
		t.Fatalf("hold account = %d, want 4 TON", got)
	}
	if err := l.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
}

func TestHeldFundsCannotBeSpentTwice(t *testing.T) {
	l, holds := holdFixture(t)

	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(8_000_000_000), at); err != nil {
		t.Fatalf("Place: %v", err)
	}

	// 10 TON deposited, 8 held, so only 2 remain spendable.
	if _, err := l.Transfer("tx_spend", "key_spend", "purchase", "user:1", "fees", ton(3_000_000_000), at); err == nil {
		t.Fatal("held funds must not be spendable")
	}
	if _, err := l.Transfer("tx_ok", "key_ok", "purchase", "user:1", "fees", ton(2_000_000_000), at); err != nil {
		t.Fatalf("the unheld remainder must still be spendable: %v", err)
	}
}

func TestPlaceFailsWhenBalanceCannotCoverIt(t *testing.T) {
	l, holds := holdFixture(t)

	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(11_000_000_000), at); err == nil {
		t.Fatal("holding more than the balance must fail")
	}
	if got := mustBalance(t, l, "user:1"); got != 10_000_000_000 {
		t.Fatalf("a failed hold must not move anything, balance = %d", got)
	}
	if _, err := holds.Get("hold_1"); err == nil {
		t.Fatal("a failed hold must not be recorded")
	}
}

func TestCaptureFullAmount(t *testing.T) {
	l, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(4_000_000_000), at); err != nil {
		t.Fatal(err)
	}

	held, err := holds.Capture("hold_1", "tx_cap", "key_cap", "fees", ton(4_000_000_000), at)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if held.State != HoldStateCaptured {
		t.Fatalf("state = %s", held.State)
	}

	if got := mustBalance(t, l, "hold:1"); got != 0 {
		t.Fatalf("the hold account must be left at zero, got %d", got)
	}
	if got := mustBalance(t, l, "fees"); got != 4_000_000_000 {
		t.Fatalf("destination = %d", got)
	}
	if got := mustBalance(t, l, "user:1"); got != 6_000_000_000 {
		t.Fatalf("spendable = %d", got)
	}
	if err := l.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
}

func TestPartialCaptureReturnsTheRemainder(t *testing.T) {
	l, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(4_000_000_000), at); err != nil {
		t.Fatal(err)
	}

	held, err := holds.Capture("hold_1", "tx_cap", "key_cap", "fees", ton(1_500_000_000), at)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if held.Captured.Minor() != 1_500_000_000 {
		t.Fatalf("captured = %d", held.Captured.Minor())
	}

	if got := mustBalance(t, l, "hold:1"); got != 0 {
		t.Fatalf("no value may be stranded in the hold account, got %d", got)
	}
	if got := mustBalance(t, l, "fees"); got != 1_500_000_000 {
		t.Fatalf("destination = %d", got)
	}
	// 10 - 4 held, then 2.5 of the hold came back.
	if got := mustBalance(t, l, "user:1"); got != 8_500_000_000 {
		t.Fatalf("owner = %d, want 8.5 TON", got)
	}
	if err := l.Audit(); err != nil {
		t.Fatalf("Audit: %v", err)
	}
}

func TestCaptureCannotExceedTheHold(t *testing.T) {
	_, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(4_000_000_000), at); err != nil {
		t.Fatal(err)
	}
	if _, err := holds.Capture("hold_1", "tx_cap", "key_cap", "fees", ton(4_000_000_001), at); err == nil {
		t.Fatal("capturing more than was held must fail")
	}
}

func TestReleaseReturnsEverything(t *testing.T) {
	l, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(4_000_000_000), at); err != nil {
		t.Fatal(err)
	}

	held, err := holds.Release("hold_1", "tx_rel", "key_rel", at)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if held.State != HoldStateReleased {
		t.Fatalf("state = %s", held.State)
	}
	if got := mustBalance(t, l, "user:1"); got != 10_000_000_000 {
		t.Fatalf("release must restore the full balance, got %d", got)
	}
	if got := mustBalance(t, l, "hold:1"); got != 0 {
		t.Fatalf("hold account = %d", got)
	}
}

func TestASettledHoldCannotBeSettledAgain(t *testing.T) {
	_, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(4_000_000_000), at); err != nil {
		t.Fatal(err)
	}
	if _, err := holds.Capture("hold_1", "tx_cap", "key_cap", "fees", ton(4_000_000_000), at); err != nil {
		t.Fatal(err)
	}

	if _, err := holds.Capture("hold_1", "tx_cap2", "key_cap2", "fees", ton(1), at); err == nil {
		t.Fatal("capturing an already-captured hold must fail")
	}
	if _, err := holds.Release("hold_1", "tx_rel", "key_rel", at); err == nil {
		t.Fatal("releasing an already-captured hold must fail")
	}
}

func TestReleasedHoldCannotBeCaptured(t *testing.T) {
	_, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(1_000_000_000), at); err != nil {
		t.Fatal(err)
	}
	if _, err := holds.Release("hold_1", "tx_rel", "key_rel", at); err != nil {
		t.Fatal(err)
	}
	if _, err := holds.Capture("hold_1", "tx_cap", "key_cap", "fees", ton(1_000_000_000), at); err == nil {
		t.Fatal("capturing a released hold must fail")
	}
}

func TestHoldMustUseAHoldAccount(t *testing.T) {
	_, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "fees", ton(1), at); err == nil {
		t.Fatal("a system account must not be usable as a hold account")
	}
}

func TestDuplicateHoldIDIsRejected(t *testing.T) {
	_, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_a", "key_a", "user:1", "hold:1", ton(1_000_000_000), at); err != nil {
		t.Fatal(err)
	}
	if _, err := holds.Place("hold_1", "tx_b", "key_b", "user:1", "hold:1", ton(1_000_000_000), at); err == nil {
		t.Fatal("reusing a hold id must be rejected")
	}
}

func TestReplayedHoldDoesNotDoubleReserve(t *testing.T) {
	l, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(3_000_000_000), at); err != nil {
		t.Fatal(err)
	}
	// A redelivery of the same command reaches Place with a new hold id but the
	// same idempotency key: the ledger posting is a replay, so nothing moves.
	_, err := holds.Place("hold_2", "tx_hold_retry", "key_hold", "user:1", "hold:1", ton(3_000_000_000), at)
	if err != nil {
		t.Fatalf("a replayed posting must not error: %v", err)
	}
	if got := mustBalance(t, l, "hold:1"); got != 3_000_000_000 {
		t.Fatalf("hold account = %d: the reservation was applied twice", got)
	}
}

func TestAvailableIsTheSpendableBalance(t *testing.T) {
	_, holds := holdFixture(t)
	if _, err := holds.Place("hold_1", "tx_hold", "key_hold", "user:1", "hold:1", ton(4_000_000_000), at); err != nil {
		t.Fatal(err)
	}
	avail, err := holds.Available("user:1")
	if err != nil {
		t.Fatalf("Available: %v", err)
	}
	if avail.Minor() != 6_000_000_000 {
		t.Fatalf("available = %d, want 6 TON", avail.Minor())
	}
	if avail.Asset() != money.AssetTON {
		t.Fatalf("asset = %s", avail.Asset())
	}
}
