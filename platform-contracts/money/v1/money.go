// Package moneyv1 is the ecosystem's representation of value.
//
// It lives in platform-contracts rather than inside the wallet because a price
// crosses service boundaries: creator quotes one, the wallet charges it, and
// revenue splits it. A type that travels between services is a contract. The
// alternative — each service declaring its own Money — is the parallel-copy
// mistake M-01 exists to prevent: two definitions of what an amount is diverge
// the first time one of them gains a field.
//
// It sits here and not in the SDK because it is pure data with no I/O, which is
// exactly the line PC-01 draws between the two repositories.
//
// Three rules govern everything here:
//
//  1. An amount is an integer count of an asset's smallest indivisible unit.
//     Never a float. 0.1 + 0.2 != 0.3 in binary floating point, and a ledger
//     that cannot add is not a ledger. Floats do not appear in this package,
//     not even for parsing a human-typed number.
//
//  2. An amount carries its asset. There is no bare number anywhere, so adding
//     TON to an internal credit fails loudly instead of producing a wrong
//     number quietly.
//
//  3. A signed Amount exists only inside a ledger entry, where one side of a
//     movement must be negative. Everything a caller can reach — every API
//     argument, every parsed input — is a Positive, a type whose constructor
//     refuses zero and refuses anything below it. A negative number cannot
//     travel into a withdrawal and quietly become a deposit, because it cannot
//     be constructed in the first place.
package moneyv1

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Asset identifies a unit of value the ecosystem can hold.
type Asset string

const (
	// AssetTON is Toncoin. Its smallest unit is the nanoton: 1 TON = 1e9 nanoton.
	AssetTON Asset = "TON"

	// AssetCredit is the internal currency. It uses the same 9 decimals as TON
	// so that a balance carried over from botpay maps across one to one — over
	// there, credit was stored in nano units in the same int64 shape.
	AssetCredit Asset = "CREDIT"
)

// Spec describes an asset's shape.
type Spec struct {
	Asset Asset

	// Decimals is how many decimal places the asset has: one whole unit equals
	// 10^Decimals minor units.
	Decimals int32

	// Symbol is how the amount is shown to a person.
	Symbol string

	// Enabled reports whether the wallet currently accepts this asset. A
	// disabled asset still parses and still reads back from the ledger, so
	// historical rows never become unreadable.
	Enabled bool

	// Withdrawable reports whether value in this asset may leave the wallet to
	// an external account. Internal credit is spendable but not withdrawable:
	// letting it out would turn promotional issuance into real money.
	Withdrawable bool
}

// Registry is the set of assets this deployment knows about.
type Registry struct {
	specs map[Asset]Spec
}

// NewRegistry returns the default registry: TON enabled and withdrawable, the
// internal credit declared but disabled, and never withdrawable.
func NewRegistry() *Registry {
	return &Registry{specs: map[Asset]Spec{
		AssetTON: {
			Asset: AssetTON, Decimals: 9, Symbol: "TON",
			Enabled: true, Withdrawable: true,
		},
		AssetCredit: {
			Asset: AssetCredit, Decimals: 9, Symbol: "credit",
			Enabled: false, Withdrawable: false,
		},
	}}
}

// RegistryFromSpecs builds a registry from specs loaded elsewhere — in
// practice, from the assets table, so the running service and the schema agree
// on what an asset is rather than each holding its own copy.
func RegistryFromSpecs(specs map[Asset]Spec) *Registry {
	copied := make(map[Asset]Spec, len(specs))
	for a, s := range specs {
		s.Asset = a
		copied[a] = s
	}
	return &Registry{specs: copied}
}

// Enable turns an asset on. It is the single switch that makes the internal
// currency real; nothing else in the ledger has to change.
func (r *Registry) Enable(a Asset) error {
	s, ok := r.specs[a]
	if !ok {
		return fmt.Errorf("money: unknown asset %q", a)
	}
	s.Enabled = true
	r.specs[a] = s
	return nil
}

// Spec returns the asset's shape.
func (r *Registry) Spec(a Asset) (Spec, error) {
	s, ok := r.specs[a]
	if !ok {
		return Spec{}, fmt.Errorf("money: unknown asset %q", a)
	}
	return s, nil
}

// SetWithdrawable changes whether an asset may leave the wallet. It exists so
// that the rule is configuration rather than a constant, and so that taking
// the permission away is possible without a deploy.
func (r *Registry) SetWithdrawable(a Asset, withdrawable bool) error {
	s, ok := r.specs[a]
	if !ok {
		return fmt.Errorf("money: unknown asset %q", a)
	}
	s.Withdrawable = withdrawable
	r.specs[a] = s
	return nil
}

// IsEnabled reports whether new movements in this asset are accepted.
func (r *Registry) IsEnabled(a Asset) bool {
	s, ok := r.specs[a]
	return ok && s.Enabled
}

// IsWithdrawable reports whether this asset may leave the wallet.
func (r *Registry) IsWithdrawable(a Asset) bool {
	s, ok := r.specs[a]
	return ok && s.Withdrawable
}

// Assets lists every known asset.
func (r *Registry) Assets() []Asset {
	out := make([]Asset, 0, len(r.specs))
	for a := range r.specs {
		out = append(out, a)
	}
	return out
}

// ── Amount ─────────────────────────────────────────────────────────────────

// Amount is a signed quantity of one asset, counted in that asset's minor
// units.
//
// Signed, because a ledger entry must be able to say "this account lost this
// much". A caller never constructs one directly for an API call: the public
// surface takes Positive, and the only way to get a negative Amount is to
// negate one deliberately while building entries.
//
// The zero Amount has an empty asset and is not usable; construct with New,
// Zero, or Positive.Amount.
type Amount struct {
	asset Asset
	minor int64
}

// New builds a signed Amount. It is for building ledger entries. Anything
// reachable from outside the domain takes Positive instead.
func New(asset Asset, minorUnits int64) (Amount, error) {
	if asset == "" {
		return Amount{}, fmt.Errorf("money: asset is required")
	}
	return Amount{asset: asset, minor: minorUnits}, nil
}

// MustNew is New for constants and tests; it panics on an invalid asset.
func MustNew(asset Asset, minorUnits int64) Amount {
	a, err := New(asset, minorUnits)
	if err != nil {
		panic(err)
	}
	return a
}

// Zero returns the zero amount of an asset.
func Zero(asset Asset) Amount { return Amount{asset: asset, minor: 0} }

// Asset returns the amount's asset.
func (a Amount) Asset() Asset { return a.asset }

// Minor returns the raw count of minor units.
func (a Amount) Minor() int64 { return a.minor }

// IsZero reports whether the amount is exactly zero.
func (a Amount) IsZero() bool { return a.minor == 0 }

// IsNegative reports whether the amount is below zero.
func (a Amount) IsNegative() bool { return a.minor < 0 }

// IsPositive reports whether the amount is above zero.
func (a Amount) IsPositive() bool { return a.minor > 0 }

// Add returns a+b. It fails when the assets differ or the sum overflows.
func (a Amount) Add(b Amount) (Amount, error) {
	if err := a.sameAsset(b); err != nil {
		return Amount{}, err
	}
	sum := a.minor + b.minor
	// Overflow happened when both operands share a sign the result does not.
	if (a.minor > 0 && b.minor > 0 && sum < 0) || (a.minor < 0 && b.minor < 0 && sum >= 0) {
		return Amount{}, fmt.Errorf("money: %s overflow adding %d and %d", a.asset, a.minor, b.minor)
	}
	return Amount{asset: a.asset, minor: sum}, nil
}

// Sub returns a-b.
func (a Amount) Sub(b Amount) (Amount, error) {
	neg, err := b.Neg()
	if err != nil {
		return Amount{}, err
	}
	return a.Add(neg)
}

// Neg returns -a. It fails on the one value that has no positive counterpart.
func (a Amount) Neg() (Amount, error) {
	if a.minor == math.MinInt64 {
		return Amount{}, fmt.Errorf("money: %s cannot negate %d", a.asset, a.minor)
	}
	return Amount{asset: a.asset, minor: -a.minor}, nil
}

// Cmp compares a and b: -1, 0 or 1. It fails when the assets differ.
func (a Amount) Cmp(b Amount) (int, error) {
	if err := a.sameAsset(b); err != nil {
		return 0, err
	}
	switch {
	case a.minor < b.minor:
		return -1, nil
	case a.minor > b.minor:
		return 1, nil
	default:
		return 0, nil
	}
}

// GreaterOrEqual reports whether a >= b.
func (a Amount) GreaterOrEqual(b Amount) (bool, error) {
	c, err := a.Cmp(b)
	if err != nil {
		return false, err
	}
	return c >= 0, nil
}

func (a Amount) sameAsset(b Amount) error {
	if a.asset != b.asset {
		return fmt.Errorf("money: asset mismatch: %q and %q", a.asset, b.asset)
	}
	return nil
}

func (a Amount) String() string {
	return fmt.Sprintf("%d %s(minor)", a.minor, a.asset)
}

// ── Positive ───────────────────────────────────────────────────────────────

// Positive is an amount proven to be strictly greater than zero.
//
// It exists so that "the amount must be positive" is checked once, at the only
// place a Positive can be created, instead of being re-checked by every
// function that handles money and forgotten by one of them. A deposit, a
// payment, a withdrawal and a hold all take a Positive, so a negative number
// has no path into any of them — and the bug where a negative withdrawal
// increases a balance cannot be written.
//
// The zero Positive is not usable; Validate rejects it.
type Positive struct {
	amount Amount
}

// NewPositive builds a Positive from a count of minor units. Zero and anything
// below it are refused here, once, for the whole system.
func NewPositive(asset Asset, minorUnits int64) (Positive, error) {
	if asset == "" {
		return Positive{}, fmt.Errorf("money: asset is required")
	}
	if minorUnits <= 0 {
		return Positive{}, fmt.Errorf("money: amount must be greater than zero, got %d %s", minorUnits, asset)
	}
	return Positive{amount: Amount{asset: asset, minor: minorUnits}}, nil
}

// MustPositive is NewPositive for constants and tests; it panics on a
// non-positive amount.
func MustPositive(asset Asset, minorUnits int64) Positive {
	p, err := NewPositive(asset, minorUnits)
	if err != nil {
		panic(err)
	}
	return p
}

// Validate rejects the zero Positive, which can only appear if someone
// declared the struct instead of constructing it.
func (p Positive) Validate() error {
	if p.amount.asset == "" || p.amount.minor <= 0 {
		return fmt.Errorf("money: uninitialised amount")
	}
	return nil
}

// Amount returns the signed view, for building a ledger entry.
func (p Positive) Amount() Amount { return p.amount }

// Neg returns the negative counterpart, for the debit side of an entry.
func (p Positive) Neg() (Amount, error) { return p.amount.Neg() }

// Asset returns the asset.
func (p Positive) Asset() Asset { return p.amount.asset }

// Minor returns the raw count of minor units, always above zero.
func (p Positive) Minor() int64 { return p.amount.minor }

// Cmp compares two positive amounts of the same asset.
func (p Positive) Cmp(q Positive) (int, error) { return p.amount.Cmp(q.amount) }

func (p Positive) String() string { return p.amount.String() }

// ── Parsing and formatting ─────────────────────────────────────────────────

// ParsePositive turns a human or wire decimal string into a Positive, without
// ever touching a float.
//
// "1.5" in TON becomes 1500000000 nanoton exactly. A value with more decimal
// places than the asset has is refused rather than silently truncated —
// truncation is how botpay's TONToNano lost nano units, and a wallet must not
// decide on its own to round someone's money.
//
// A leading "-" is refused here, so a negative number cannot enter the system
// through a parsed field.
func ParsePositive(r *Registry, asset Asset, s string) (Positive, error) {
	spec, err := r.Spec(asset)
	if err != nil {
		return Positive{}, err
	}

	s = strings.TrimSpace(s)
	if s == "" {
		return Positive{}, fmt.Errorf("money: empty amount")
	}
	if strings.HasPrefix(s, "-") {
		return Positive{}, fmt.Errorf("money: amount must be greater than zero, got %q", s)
	}
	s = strings.TrimPrefix(s, "+")

	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if hasFrac && frac == "" {
		return Positive{}, fmt.Errorf("money: malformed amount %q", s)
	}
	if int32(len(frac)) > spec.Decimals {
		return Positive{}, fmt.Errorf(
			"money: %s has %d decimal places but %q has %d; refusing to round",
			asset, spec.Decimals, s, len(frac))
	}

	minor, err := digitsToInt64(whole)
	if err != nil {
		return Positive{}, fmt.Errorf("money: %q: %w", s, err)
	}
	for i := int32(0); i < spec.Decimals; i++ {
		minor, err = mul10(minor)
		if err != nil {
			return Positive{}, fmt.Errorf("money: %q: %w", s, err)
		}
	}

	if frac != "" {
		padded := frac + strings.Repeat("0", int(spec.Decimals)-len(frac))
		fracVal, err := digitsToInt64(padded)
		if err != nil {
			return Positive{}, fmt.Errorf("money: %q: %w", s, err)
		}
		if minor > math.MaxInt64-fracVal {
			return Positive{}, fmt.Errorf("money: %q overflows", s)
		}
		minor += fracVal
	}

	return NewPositive(asset, minor)
}

// digitsToInt64 parses a run of ASCII digits, rejecting anything else. It is
// deliberately stricter than strconv: no sign, no exponent, no underscore.
func digitsToInt64(s string) (int64, error) {
	if s == "" {
		return 0, fmt.Errorf("no digits")
	}
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("unexpected character %q", c)
		}
		var err error
		if n, err = mul10(n); err != nil {
			return 0, err
		}
		d := int64(c - '0')
		if n > math.MaxInt64-d {
			return 0, fmt.Errorf("overflows")
		}
		n += d
	}
	return n, nil
}

func mul10(n int64) (int64, error) {
	if n > math.MaxInt64/10 {
		return 0, fmt.Errorf("overflows")
	}
	return n * 10, nil
}

// Format renders an amount for a person, using the asset's decimals. It is
// presentation only — never parse this back, use Minor.
func (a Amount) Format(r *Registry) (string, error) {
	spec, err := r.Spec(a.asset)
	if err != nil {
		return "", err
	}
	neg := a.minor < 0
	v := a.minor
	if neg {
		// Negating MinInt64 overflows; refuse rather than print a wrong number.
		if v == math.MinInt64 {
			return "", fmt.Errorf("money: cannot format %d", v)
		}
		v = -v
	}
	var s string
	if spec.Decimals == 0 {
		s = fmt.Sprintf("%d %s", v, spec.Symbol)
	} else {
		div := int64(1)
		for i := int32(0); i < spec.Decimals; i++ {
			div *= 10
		}
		whole := v / div
		frac := v % div
		fracStr := strings.TrimRight(fmt.Sprintf("%0*d", spec.Decimals, frac), "0")
		if fracStr == "" {
			s = fmt.Sprintf("%d %s", whole, spec.Symbol)
		} else {
			s = fmt.Sprintf("%d.%s %s", whole, fracStr, spec.Symbol)
		}
	}
	if neg {
		return "-" + s, nil
	}
	return s, nil
}

// Format renders a positive amount for a person.
func (p Positive) Format(r *Registry) (string, error) { return p.amount.Format(r) }

// ── the wire form ──────────────────────────────────────────────────────────
//
// An Amount's fields are unexported, so without these it could not cross a
// service boundary at all — and a contract type that cannot be serialized is
// not a contract. Two decisions are encoded here:
//
//   - The minor units travel as a STRING, not a JSON number. JSON numbers are
//     IEEE-754 doubles to most parsers, exact only below 2^53. In nanoton that
//     ceiling is about 9,007,199 TON — a number a platform-wide total can
//     reach — and above it a JavaScript or Python consumer would silently
//     round someone's balance. A string cannot be rounded by a parser.
//
//   - Unmarshalling into a Positive re-checks the sign. The type's promise is
//     that it is above zero; a promise that holds in memory but not after a
//     round trip is no promise at all. So a negative amount cannot even be
//     decoded into a Positive, let alone passed to a withdrawal.

// wireAmount is the JSON shape of both Amount and Positive.
type wireAmount struct {
	Asset Asset  `json:"asset"`
	Minor string `json:"minor"`
}

// MarshalJSON writes {"asset":"TON","minor":"5000000000"}.
func (a Amount) MarshalJSON() ([]byte, error) {
	if a.asset == "" {
		return nil, fmt.Errorf("money: cannot marshal an amount with no asset")
	}
	return json.Marshal(wireAmount{Asset: a.asset, Minor: strconv.FormatInt(a.minor, 10)})
}

// UnmarshalJSON reads the wire form back.
func (a *Amount) UnmarshalJSON(data []byte) error {
	w, err := decodeWireAmount(data)
	if err != nil {
		return err
	}
	minor, err := strconv.ParseInt(w.Minor, 10, 64)
	if err != nil {
		return fmt.Errorf("money: minor units %q: %w", w.Minor, err)
	}
	a.asset, a.minor = w.Asset, minor
	return nil
}

// MarshalJSON writes the same shape as Amount.
func (p Positive) MarshalJSON() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p.amount.MarshalJSON()
}

// UnmarshalJSON reads the wire form and refuses anything at or below zero, so
// the type's invariant survives the trip.
func (p *Positive) UnmarshalJSON(data []byte) error {
	var a Amount
	if err := a.UnmarshalJSON(data); err != nil {
		return err
	}
	out, err := NewPositive(a.asset, a.minor)
	if err != nil {
		return err
	}
	*p = out
	return nil
}

func decodeWireAmount(data []byte) (wireAmount, error) {
	var w wireAmount
	if err := json.Unmarshal(data, &w); err != nil {
		return w, fmt.Errorf("money: %w", err)
	}
	if w.Asset == "" {
		return w, fmt.Errorf("money: an amount on the wire must name its asset")
	}
	if w.Minor == "" {
		return w, fmt.Errorf("money: an amount on the wire must carry its minor units")
	}
	return w, nil
}
