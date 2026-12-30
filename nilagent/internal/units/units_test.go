package units

import (
	"math"
	"testing"
)

func TestUnitsConvertOnlyWithinTheirKind(t *testing.T) {
	cases := []struct {
		v        float64
		from, to string
		want     float64
		ok       bool
	}{
		{1, "km", "m", 1000, true}, {100, "c", "f", 212, true}, {32, "f", "c", 0, true}, {1, "gib", "mib", 1024, true},
		{1, "kg", "m", 0, false}, {1, "c", "m", 0, false}, {1, "m", "c", 0, false}, {1, "parsec", "m", 0, false},
	}
	for _, c := range cases {
		got, ok := Convert(c.v, c.from, c.to)
		if ok != c.ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%v %s to %s: %v %v", c.v, c.from, c.to, got, ok)
		}
	}
	if len(Names()) < 20 {
		t.Error("the unit table did not load")
	}
}
