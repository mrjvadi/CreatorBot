package legacy

import (
	"math"
	"testing"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

// ── the rounding bug this shim exists to not repeat ────────────────────────

// botpayToNano is botpay's conversion, copied verbatim from
// internal/wallet/wallet.go:376, so the test compares against the real thing
// rather than a description of it.
func botpayToNano(ton float64) int64 { return int64(ton * 1e9) }

func TestRoundingFixesTheTruncationBug(t *testing.T) {
	// These are ordinary two-decimal prices — the shape a bot actually sends.
	// Each one loses a nanoton to truncation, every time, silently.
	cases := []struct {
		ton      float64
		wantNano int64
	}{
		{2.01, 2_010_000_000},
		{2.03, 2_030_000_000},
		{2.11, 2_110_000_000},
		{4.02, 4_020_000_000},
		{4.10, 4_100_000_000},
	}
	for _, c := range cases {
		if lost := c.wantNano - botpayToNano(c.ton); lost != 1 {
			t.Fatalf("premise wrong: botpay's conversion of %v loses %d nanoton, expected 1", c.ton, lost)
		}

		got, err := ToNano(c.ton)
		if err != nil {
			t.Fatalf("ToNano(%v): %v", c.ton, err)
		}
		if got.Minor() != c.wantNano {
			t.Errorf("ToNano(%v) = %d, want %d", c.ton, got.Minor(), c.wantNano)
		}
	}
}

// TestNoTwoDecimalPriceLosesANanoton sweeps every two-decimal amount up to
// 2000 TON, the range real prices live in, and checks none of them drifts.
//
// The point is the contrast: botpay's conversion is wrong on thousands of
// perfectly ordinary prices, not on exotic ones.
func TestNoTwoDecimalPriceLosesANanoton(t *testing.T) {
	var botpayWrong int
	for i := 1; i <= 200_000; i++ {
		ton := float64(i) / 100.0
		exact := int64(i) * 10_000_000

		got, err := ToNano(ton)
		if err != nil {
			t.Fatalf("ToNano(%v): %v", ton, err)
		}
		if got.Minor() != exact {
			t.Fatalf("ToNano(%.2f) = %d, want %d", ton, got.Minor(), exact)
		}
		if botpayToNano(ton) != exact {
			botpayWrong++
		}
	}
	if botpayWrong == 0 {
		t.Fatal("premise wrong: botpay's conversion was expected to drift on ordinary prices")
	}
	t.Logf("botpay's conversion drifts on %d of 200000 ordinary two-decimal prices; this one on none", botpayWrong)
}

func TestExactValuesAreUnchanged(t *testing.T) {
	cases := map[float64]int64{
		1:           1_000_000_000,
		0.5:         500_000_000,
		12.34:       12_340_000_000,
		0.000000001: 1,
		1000:        1_000_000_000_000,
	}
	for ton, want := range cases {
		got, err := ToNano(ton)
		if err != nil {
			t.Fatalf("ToNano(%v): %v", ton, err)
		}
		if got.Minor() != want {
			t.Errorf("ToNano(%v) = %d, want %d", ton, got.Minor(), want)
		}
	}
}

// ── a negative can no longer get through ───────────────────────────────────

func TestNegativeAndZeroAreRefused(t *testing.T) {
	// botpay's own comment noted that a negative "deduction" adds credit. The
	// only reason that was ever reachable is that the wire type allowed it;
	// here it cannot get past the door.
	for _, ton := range []float64{-1, -0.000000001, -1000000, 0, -0.0} {
		if _, err := ToNano(ton); err == nil {
			t.Errorf("ToNano(%v) must be refused", ton)
		}
	}
}

func TestNaNAndInfinityAreRefused(t *testing.T) {
	for _, ton := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := ToNano(ton); err == nil {
			t.Errorf("ToNano(%v) must be refused", ton)
		}
	}
}

func TestAmountsBeyondTheFormatAreRefusedNotRounded(t *testing.T) {
	// Above about 9,007,199 TON a float64 cannot name every nanoton. A caller
	// asking for a number the format cannot carry gets an error rather than a
	// figure that is nearly right.
	if _, err := ToNano(MaxTON + 1); err == nil {
		t.Fatal("an amount beyond the format's precision must be refused")
	}
	if _, err := ToNano(1e18); err == nil {
		t.Fatal("an absurd amount must be refused")
	}
	// The limit itself is fine.
	if _, err := ToNano(MaxTON); err != nil {
		t.Fatalf("the limit itself must be accepted: %v", err)
	}
}

// ── going back out ─────────────────────────────────────────────────────────

func TestRoundTripThroughTheLegacyShape(t *testing.T) {
	for _, nano := range []int64{1, 500_000_000, 1_000_000_000, 2_290_000_000, 12_340_000_000} {
		ton, err := FromNano(nano)
		if err != nil {
			t.Fatalf("FromNano(%d): %v", nano, err)
		}
		back, err := ToNano(ton)
		if err != nil {
			t.Fatalf("ToNano(%v): %v", ton, err)
		}
		if back.Minor() != nano {
			t.Errorf("%d nanoton round-tripped to %d", nano, back.Minor())
		}
	}
}

func TestABalanceTooLargeToReportExactlyIsAnError(t *testing.T) {
	// A caller that cannot be told its balance exactly should know that, not
	// be handed a number that is nearly right.
	if _, err := FromNano(int64(MaxTON*1e9) + 1_000_000_000); err == nil {
		t.Fatal("a balance beyond the format must not be reported as a rounded float")
	}
}

func TestFromAmountRefusesOtherAssets(t *testing.T) {
	credit := moneyv1.MustNew(moneyv1.AssetCredit, 1_000_000_000)
	if _, err := FromAmount(credit); err == nil {
		t.Fatal("this API only speaks TON; another asset must not be silently reported as TON")
	}
	ton := moneyv1.MustNew(moneyv1.AssetTON, 1_500_000_000)
	got, err := FromAmount(ton)
	if err != nil {
		t.Fatalf("FromAmount: %v", err)
	}
	if got != 1.5 {
		t.Fatalf("FromAmount = %v, want 1.5", got)
	}
}

func TestZeroIsAllowedOnlyWhereItMeansSomething(t *testing.T) {
	// An open invoice's amount of zero means "any amount", so it is a legal
	// value there even though it is never a legal amount to charge.
	got, err := ToNanoSigned(0)
	if err != nil || got != 0 {
		t.Fatalf("ToNanoSigned(0) = %d, %v", got, err)
	}
	if _, err := ToNanoSigned(-1); err == nil {
		t.Fatal("a negative is still meaningless here")
	}
	got, err = ToNanoSigned(2.29)
	if err != nil {
		t.Fatal(err)
	}
	if got != 2_290_000_000 {
		t.Fatalf("ToNanoSigned(2.29) = %d, want the rounded value", got)
	}
}

// ── idempotency keys ───────────────────────────────────────────────────────

func TestKeysAreScopedSoServicesCannotCollide(t *testing.T) {
	// botpay keyed on whichever of ref / idempotency_key / reason was set, so
	// two services sending the same reason for different work collided.
	a, err := IdempotencyKeyFor("botmanager", 1, "plan:pro", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := IdempotencyKeyFor("ads-bot", 1, "plan:pro", "")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two services sending the same ref must not share a key")
	}

	c, err := IdempotencyKeyFor("botmanager", 2, "plan:pro", "")
	if err != nil {
		t.Fatal(err)
	}
	if a == c {
		t.Fatal("two users must not share a key")
	}
}

func TestAnExplicitKeyWinsOverTheRef(t *testing.T) {
	withKey, err := IdempotencyKeyFor("botmanager", 1, "plan:pro", "explicit-key")
	if err != nil {
		t.Fatal(err)
	}
	withRef, err := IdempotencyKeyFor("botmanager", 1, "plan:pro", "")
	if err != nil {
		t.Fatal(err)
	}
	if withKey == withRef {
		t.Fatal("an explicitly supplied key must take precedence over the ref")
	}
}

func TestTheSameRequestAlwaysYieldsTheSameKey(t *testing.T) {
	first, err := IdempotencyKeyFor("botmanager", 42, "plan:pro", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := IdempotencyKeyFor("botmanager", 42, "plan:pro", "")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("a retry of the identical request must produce the identical key")
	}
}

func TestACallerWithNothingStableToKeyOnIsToldSo(t *testing.T) {
	// botpay fell back to Reason, which gave a caller with no ref a false
	// promise of safety. Refusing is the honest answer.
	if _, err := IdempotencyKeyFor("botmanager", 1, "", ""); err == nil {
		t.Fatal("a request with neither ref nor key cannot be made idempotent, and must say so")
	}
}
