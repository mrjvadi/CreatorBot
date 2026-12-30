package moneyv1

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestAddRejectsMixedAssets(t *testing.T) {
	ton := MustNew(AssetTON, 1_000_000_000)
	credit := MustNew(AssetCredit, 500)

	if _, err := ton.Add(credit); err == nil {
		t.Fatal("adding TON to CREDIT must fail")
	}
	if _, err := ton.Sub(credit); err == nil {
		t.Fatal("subtracting across assets must fail")
	}
	if _, err := ton.Cmp(credit); err == nil {
		t.Fatal("comparing across assets must fail")
	}
}

func TestAddDetectsOverflow(t *testing.T) {
	max := MustNew(AssetTON, math.MaxInt64)
	one := MustNew(AssetTON, 1)
	if _, err := max.Add(one); err == nil {
		t.Fatal("overflowing the positive bound must fail, not wrap")
	}

	min := MustNew(AssetTON, math.MinInt64)
	negOne := MustNew(AssetTON, -1)
	if _, err := min.Add(negOne); err == nil {
		t.Fatal("overflowing the negative bound must fail, not wrap")
	}
}

func TestNegRejectsMinInt64(t *testing.T) {
	if _, err := MustNew(AssetTON, math.MinInt64).Neg(); err == nil {
		t.Fatal("MinInt64 has no positive counterpart and must be rejected")
	}
}

func TestArithmetic(t *testing.T) {
	a := MustNew(AssetTON, 2_500_000_000)
	b := MustNew(AssetTON, 500_000_000)

	sum, err := a.Add(b)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if sum.Minor() != 3_000_000_000 {
		t.Fatalf("sum = %d", sum.Minor())
	}

	diff, err := a.Sub(b)
	if err != nil {
		t.Fatalf("Sub: %v", err)
	}
	if diff.Minor() != 2_000_000_000 {
		t.Fatalf("diff = %d", diff.Minor())
	}

	if c, _ := a.Cmp(b); c != 1 {
		t.Fatalf("Cmp = %d, want 1", c)
	}
	if ge, _ := b.GreaterOrEqual(a); ge {
		t.Fatal("0.5 TON is not >= 2.5 TON")
	}
	if ge, _ := a.GreaterOrEqual(a); !ge {
		t.Fatal("an amount is >= itself")
	}
}

// ── Positive: the type that makes a negative amount unrepresentable ────────

func TestPositiveRefusesZeroAndBelow(t *testing.T) {
	for _, v := range []int64{0, -1, -1_000_000_000, math.MinInt64} {
		if _, err := NewPositive(AssetTON, v); err == nil {
			t.Fatalf("NewPositive(%d) must fail", v)
		}
	}
	if _, err := NewPositive("", 1); err == nil {
		t.Fatal("an amount without an asset must fail")
	}
	if p, err := NewPositive(AssetTON, 1); err != nil || p.Minor() != 1 {
		t.Fatalf("the smallest positive amount must be accepted: %v", err)
	}
}

func TestUninitialisedPositiveIsCaught(t *testing.T) {
	var p Positive
	if err := p.Validate(); err == nil {
		t.Fatal("a declared-but-never-constructed Positive must not validate")
	}
	if err := MustPositive(AssetTON, 5).Validate(); err != nil {
		t.Fatalf("a constructed Positive must validate: %v", err)
	}
}

func TestPositiveNegGivesTheDebitSide(t *testing.T) {
	p := MustPositive(AssetTON, 2_000_000_000)
	neg, err := p.Neg()
	if err != nil {
		t.Fatalf("Neg: %v", err)
	}
	if neg.Minor() != -2_000_000_000 {
		t.Fatalf("Neg = %d", neg.Minor())
	}
	// The original is untouched: Positive is a value, not a mutable box.
	if p.Minor() != 2_000_000_000 {
		t.Fatalf("Neg mutated the receiver: %d", p.Minor())
	}
}

// ── parsing: no float anywhere on the way in ───────────────────────────────

func TestParsePositive(t *testing.T) {
	r := NewRegistry()
	cases := []struct {
		in   string
		want int64
	}{
		{"1", 1_000_000_000},
		{"1.5", 1_500_000_000},
		{"0.000000001", 1},
		{"12.34", 12_340_000_000},
		{" 2.25 ", 2_250_000_000},
		{"+3", 3_000_000_000},
		{".5", 500_000_000},
		// The classic float casualty: 0.1+0.2 style values must land exactly.
		{"0.3", 300_000_000},
		{"0.1", 100_000_000},
	}
	for _, c := range cases {
		got, err := ParsePositive(r, AssetTON, c.in)
		if err != nil {
			t.Fatalf("ParsePositive(%q): %v", c.in, err)
		}
		if got.Minor() != c.want {
			t.Errorf("ParsePositive(%q) = %d, want %d", c.in, got.Minor(), c.want)
		}
	}
}

func TestParsePositiveRejectsNegativeAndZero(t *testing.T) {
	r := NewRegistry()
	for _, in := range []string{"-1", "-0.5", "-0", "0", "0.0", "0.000000000"} {
		if _, err := ParsePositive(r, AssetTON, in); err == nil {
			t.Errorf("ParsePositive(%q) must fail: a negative or zero amount has no place in an operation", in)
		}
	}
}

func TestParsePositiveRefusesToRound(t *testing.T) {
	r := NewRegistry()
	// TON has 9 decimals; a tenth one would have to be dropped.
	if _, err := ParsePositive(r, AssetTON, "1.0000000001"); err == nil {
		t.Fatal("an amount with more precision than the asset must be refused, not truncated")
	}
}

func TestParsePositiveRejectsJunk(t *testing.T) {
	r := NewRegistry()
	for _, in := range []string{"", " ", "abc", "1.2.3", "1e9", "1_000", "١٢٣", "1.", "NaN", "Inf"} {
		if _, err := ParsePositive(r, AssetTON, in); err == nil {
			t.Errorf("ParsePositive(%q) must fail", in)
		}
	}
	if _, err := ParsePositive(r, Asset("DOGE"), "1"); err == nil {
		t.Error("an unknown asset must fail")
	}
}

func TestParsePositiveDetectsOverflow(t *testing.T) {
	r := NewRegistry()
	if _, err := ParsePositive(r, AssetTON, "99999999999999999999"); err == nil {
		t.Fatal("a value beyond int64 must fail, not wrap")
	}
}

func TestParseThenFormatRoundTrips(t *testing.T) {
	r := NewRegistry()
	for _, in := range []string{"1", "1.5", "0.000000001", "12.34", "1000000"} {
		p, err := ParsePositive(r, AssetTON, in)
		if err != nil {
			t.Fatalf("ParsePositive(%q): %v", in, err)
		}
		s, err := p.Format(r)
		if err != nil {
			t.Fatalf("Format: %v", err)
		}
		back, err := ParsePositive(r, AssetTON, trimSymbol(s))
		if err != nil {
			t.Fatalf("re-parsing %q: %v", s, err)
		}
		if back.Minor() != p.Minor() {
			t.Errorf("round trip of %q changed the value: %d -> %d", in, p.Minor(), back.Minor())
		}
	}
}

func trimSymbol(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			return s[:i]
		}
	}
	return s
}

// ── formatting ─────────────────────────────────────────────────────────────

func TestFormat(t *testing.T) {
	r := NewRegistry()
	cases := []struct {
		amount Amount
		want   string
	}{
		{MustNew(AssetTON, 1_000_000_000), "1 TON"},
		{MustNew(AssetTON, 1_500_000_000), "1.5 TON"},
		{MustNew(AssetTON, 1), "0.000000001 TON"},
		{MustNew(AssetTON, 0), "0 TON"},
		{MustNew(AssetTON, -2_250_000_000), "-2.25 TON"},
		// CREDIT carries the same 9 decimals as TON, so a balance coming over
		// from botpay — where credit was already stored in nano units — maps
		// across one to one.
		{MustNew(AssetCredit, 1_234_000_000), "1.234 credit"},
		{MustNew(AssetCredit, 1_000_000_000), "1 credit"},
	}
	for _, c := range cases {
		got, err := c.amount.Format(r)
		if err != nil {
			t.Fatalf("Format(%v): %v", c.amount, err)
		}
		if got != c.want {
			t.Errorf("Format = %q, want %q", got, c.want)
		}
	}
}

// ── the registry ───────────────────────────────────────────────────────────

func TestCreditUsesNineDecimalsForAOneToOneMigration(t *testing.T) {
	r := NewRegistry()
	spec, err := r.Spec(AssetCredit)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Decimals != 9 {
		t.Fatalf("CREDIT decimals = %d, want 9: botpay stores credit in nano units", spec.Decimals)
	}
	ton, err := r.Spec(AssetTON)
	if err != nil {
		t.Fatal(err)
	}
	if ton.Decimals != spec.Decimals {
		t.Fatal("TON and CREDIT must share a scale for the carried-over balances to line up")
	}
}

func TestCreditIsNotWithdrawable(t *testing.T) {
	r := NewRegistry()
	if !r.IsWithdrawable(AssetTON) {
		t.Fatal("TON must be withdrawable")
	}
	if r.IsWithdrawable(AssetCredit) {
		t.Fatal("internal credit must never be withdrawable: it would turn issuance into real money")
	}
	// Enabling an asset for spending must not quietly make it withdrawable.
	if err := r.Enable(AssetCredit); err != nil {
		t.Fatal(err)
	}
	if r.IsWithdrawable(AssetCredit) {
		t.Fatal("Enable must not grant withdrawability")
	}
}

func TestRegistryGatesTheInternalCurrency(t *testing.T) {
	r := NewRegistry()

	if !r.IsEnabled(AssetTON) {
		t.Fatal("TON must be enabled at launch")
	}
	if r.IsEnabled(AssetCredit) {
		t.Fatal("the internal credit must stay disabled until the product decision is made")
	}

	// The asset is known even while disabled, so historical rows stay readable.
	if _, err := r.Spec(AssetCredit); err != nil {
		t.Fatalf("a disabled asset must still be describable: %v", err)
	}

	if err := r.Enable(AssetCredit); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if !r.IsEnabled(AssetCredit) {
		t.Fatal("Enable did not take effect")
	}
}

func TestRegistryRejectsUnknownAsset(t *testing.T) {
	r := NewRegistry()
	if _, err := r.Spec(Asset("DOGE")); err == nil {
		t.Fatal("an unregistered asset must not resolve")
	}
	if err := r.Enable(Asset("DOGE")); err == nil {
		t.Fatal("an unregistered asset must not be enablable")
	}
	if err := r.SetWithdrawable(Asset("DOGE"), true); err == nil {
		t.Fatal("an unregistered asset must not be configurable")
	}
}

func TestNewRequiresAsset(t *testing.T) {
	if _, err := New("", 1); err == nil {
		t.Fatal("an amount without an asset is meaningless and must be rejected")
	}
}

// ── the wire form ──────────────────────────────────────────────────────────

func TestAmountRoundTripsThroughJSON(t *testing.T) {
	for _, in := range []Amount{
		MustNew(AssetTON, 5_000_000_000),
		MustNew(AssetTON, 1),
		MustNew(AssetTON, 0),
		MustNew(AssetTON, -2_250_000_000),
		MustNew(AssetCredit, 999),
		MustNew(AssetTON, math.MaxInt64),
		MustNew(AssetTON, math.MinInt64),
	} {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("Marshal(%v): %v", in, err)
		}
		var out Amount
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("Unmarshal(%s): %v", raw, err)
		}
		if out.Asset() != in.Asset() || out.Minor() != in.Minor() {
			t.Errorf("round trip changed %v into %v", in, out)
		}
	}
}

func TestMinorUnitsTravelAsAStringNotANumber(t *testing.T) {
	// Above 2^53 a JSON number is no longer exact to most parsers. In nanoton
	// that ceiling is about 9,007,199 TON, which a platform-wide total can
	// reach — so the value must not be a bare number on the wire.
	beyondFloat64 := MustNew(AssetTON, 9_007_199_254_740_993) // 2^53 + 1
	raw, err := json.Marshal(beyondFloat64)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"minor":"9007199254740993"`) {
		t.Fatalf("wire form = %s, want the minor units quoted", raw)
	}

	// And it survives: decoded through a generic map — the way a JavaScript
	// consumer would see it — the digits are still all there.
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	if generic["minor"] != "9007199254740993" {
		t.Fatalf("a generic decoder saw %v", generic["minor"])
	}

	var back Amount
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Minor() != 9_007_199_254_740_993 {
		t.Fatalf("minor = %d: precision was lost crossing the wire", back.Minor())
	}
}

func TestANegativeCannotBeDecodedIntoAPositive(t *testing.T) {
	// The whole point of the type: its promise has to survive a round trip,
	// or a negative amount could enter through a decoded request and become a
	// withdrawal that credits.
	for _, raw := range []string{
		`{"asset":"TON","minor":"-1"}`,
		`{"asset":"TON","minor":"-5000000000"}`,
		`{"asset":"TON","minor":"0"}`,
	} {
		var p Positive
		if err := json.Unmarshal([]byte(raw), &p); err == nil {
			t.Errorf("Unmarshal(%s) into a Positive must fail", raw)
		}
	}

	var ok Positive
	if err := json.Unmarshal([]byte(`{"asset":"TON","minor":"5000000000"}`), &ok); err != nil {
		t.Fatalf("a positive amount must decode: %v", err)
	}
	if ok.Minor() != 5_000_000_000 {
		t.Fatalf("minor = %d", ok.Minor())
	}
}

func TestPositiveRoundTripsThroughJSON(t *testing.T) {
	in := MustPositive(AssetTON, 1_500_000_000)
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Positive
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Minor() != in.Minor() || out.Asset() != in.Asset() {
		t.Fatalf("round trip changed %v into %v", in, out)
	}
}

func TestMalformedWireFormsAreRefused(t *testing.T) {
	for _, raw := range []string{
		`{"minor":"100"}`,                                // no asset
		`{"asset":"TON"}`,                                // no minor units
		`{"asset":"TON","minor":""}`,                     // empty minor units
		`{"asset":"TON","minor":"1.5"}`,                  // minor units are whole by definition
		`{"asset":"TON","minor":"abc"}`,                  // not a number
		`{"asset":"TON","minor":"1e9"}`,                  // no exponents
		`{"asset":"TON","minor":"99999999999999999999"}`, // beyond int64
		`"5 TON"`, // not an object
	} {
		var a Amount
		if err := json.Unmarshal([]byte(raw), &a); err == nil {
			t.Errorf("Unmarshal(%s) must fail", raw)
		}
	}
}

func TestAnUninitialisedAmountCannotBeMarshalled(t *testing.T) {
	var zero Amount
	if _, err := json.Marshal(zero); err == nil {
		t.Fatal("an amount with no asset must not reach the wire")
	}
	var zeroPositive Positive
	if _, err := json.Marshal(zeroPositive); err == nil {
		t.Fatal("an uninitialised Positive must not reach the wire")
	}
}
