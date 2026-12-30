// Package price turns upstream cost into what a customer pays. It is pure
// integer arithmetic: nano-USD in, nano-TON out, rounded up, and an overflow is
// an error rather than a wrapped number.
package price

import (
	"errors"
	"math/big"
)

// ErrOutOfRange — the result does not fit, or an input makes no sense.
var ErrOutOfRange = errors.New("price: out of range")

const (
	nanoPerUnit = 1_000_000_000
	bpOne       = 10_000
	perMillion  = 1_000_000
	maxDecimal  = 40
)

// Terms are the operator's money rules at the moment of a call.
type Terms struct {
	// MarkupBP multiplies the cost, in basis points.
	MarkupBP int64
	// RateNanoUSDPerTON is the price of one TON.
	RateNanoUSDPerTON int64
}

// Nano is the price in nano-TON of an upstream cost in nano-USD, rounded up.
func (t Terms) Nano(costNanoUSD int64) (int64, error) {
	if costNanoUSD < 0 || t.MarkupBP < bpOne || t.RateNanoUSDPerTON <= 0 {
		return 0, ErrOutOfRange
	}
	num := new(big.Int).Mul(big.NewInt(costNanoUSD), big.NewInt(t.MarkupBP))
	num.Mul(num, big.NewInt(nanoPerUnit))
	den := new(big.Int).Mul(big.NewInt(t.RateNanoUSDPerTON), big.NewInt(bpOne))
	return ceilDiv(num, den)
}

// Tokens is the upstream cost in nano-USD of a number of tokens at prices per
// million, rounded up.
func Tokens(in, out, inPerMTok, outPerMTok int64) (int64, error) {
	if in < 0 || out < 0 || inPerMTok < 0 || outPerMTok < 0 {
		return 0, ErrOutOfRange
	}
	num := new(big.Int).Mul(big.NewInt(in), big.NewInt(inPerMTok))
	num.Add(num, new(big.Int).Mul(big.NewInt(out), big.NewInt(outPerMTok)))
	return ceilDiv(num, big.NewInt(perMillion))
}

// NanoUSD reads a decimal amount of USD, such as an upstream's cost field,
// rounded up to nano-USD. The text never passes through a float.
func NanoUSD(decimal string) (int64, error) {
	if len(decimal) > maxDecimal {
		return 0, ErrOutOfRange
	}
	r, ok := new(big.Rat).SetString(decimal) //nolint:gosec // the CVE is fixed in every Go this builds with, and the text is short
	if !ok || r.Sign() < 0 {
		return 0, ErrOutOfRange
	}
	num := new(big.Int).Mul(r.Num(), big.NewInt(nanoPerUnit))
	return ceilDiv(num, r.Denom())
}

func ceilDiv(num, den *big.Int) (int64, error) {
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	if m.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, ErrOutOfRange
	}
	return q.Int64(), nil
}
