package payments_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
)

func TestOneCardFromTheSettingsKeepsTheMethodInStep(t *testing.T) {
	b := paytest.New(t).Bot("i1", paytest.Opts{})
	set := func(number, holder string) (on []string, enabled bool) {
		t.Helper()
		if err := b.SetSingleCard(ctx, number, holder); err != nil {
			t.Fatal(err)
		}
		m, err := b.Method(ctx, payments.KindCard)
		if err != nil {
			t.Fatal(err)
		}
		cards, err := b.Cards(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cards {
			if c.Enabled {
				on = append(on, c.Number+" "+c.Holder)
			}
		}
		return on, m.Enabled
	}
	for _, step := range []struct {
		number, holder string
		want           string
	}{
		{cardA, "A", cardA + " A"},
		{cardA, "A2", cardA + " A2"},
		{cardB, "B", cardB + " B"},
		{"", "", ""},
		{cardA, "A", cardA + " A"},
	} {
		on, enabled := set(step.number, step.holder)
		got := ""
		if len(on) == 1 {
			got = on[0]
		}
		if len(on) > 1 || got != step.want || enabled != (step.want != "") {
			t.Fatalf("%q: cards on %v, method %v", step.number, on, enabled)
		}
	}
}
