package price_test

import (
	"math"
	"testing"

	"github.com/mrjvadi/aigate/internal/price"
)

func TestAPriceIsAlwaysRoundedUp(t *testing.T) {
	terms := price.Terms{MarkupBP: 10_000, RateNanoUSDPerTON: 3_000_000_000}
	for name, c := range map[string]struct{ cost, want int64 }{
		"one nano-usd is not free": {1, 1},
		"exact":                    {3_000_000_000, 1_000_000_000},
		"a third rounds up":        {1_000_000_000, 333_333_334},
		"nothing costs nothing":    {0, 0},
	} {
		got, err := terms.Nano(c.cost)
		if err != nil || got != c.want {
			t.Errorf("%s: %d %v, want %d", name, got, err, c.want)
		}
	}
	marked := price.Terms{MarkupBP: 15_000, RateNanoUSDPerTON: 1_000_000_000}
	if got, _ := marked.Nano(3); got != 5 {
		t.Errorf("markup 1.5 of 3 = %d, want 5", got)
	}
	if got, _ := price.Tokens(1, 0, 1, 0); got != 1 {
		t.Errorf("one token at one nano-usd per million = %d, want 1", got)
	}
	if got, _ := price.NanoUSD("0.0000000001"); got != 1 {
		t.Errorf("a tenth of a nano-usd = %d, want 1", got)
	}
	if got, _ := price.NanoUSD("5.616e-3"); got != 5_616_000 {
		t.Errorf("exponent form = %d", got)
	}
}

func TestAnOverflowOrAnImpossibleTermIsAnError(t *testing.T) {
	huge := price.Terms{MarkupBP: 1_000_000, RateNanoUSDPerTON: 1}
	if _, err := huge.Nano(math.MaxInt64); err == nil {
		t.Error("overflow accepted")
	}
	if _, err := price.Tokens(math.MaxInt64, math.MaxInt64, math.MaxInt64, math.MaxInt64); err == nil {
		t.Error("token overflow accepted")
	}
	for name, terms := range map[string]price.Terms{"no rate": {MarkupBP: 10_000}, "below cost": {MarkupBP: 1, RateNanoUSDPerTON: 1}} {
		if _, err := terms.Nano(1); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	for _, s := range []string{"-1", "abc", "1e400", ""} {
		if _, err := price.NanoUSD(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}
