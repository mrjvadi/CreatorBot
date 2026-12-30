package trackcode_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/trackcode"
)

func TestEveryRowHasItsOwnShortCodeAndTheCodeLeadsBack(t *testing.T) {
	s := trackcode.New("vpn:payment:inst_A")
	seen := map[string]int64{}
	for row := int64(1); row <= 50_000; row++ {
		c := s.Code(row)
		if len(c) != trackcode.Len {
			t.Fatalf("row %d: code %q", row, c)
		}
		if other, dup := seen[c]; dup {
			t.Fatalf("rows %d and %d share %q", row, other, c)
		}
		seen[c] = row
		if got, ok := s.Row(c); !ok || got != row {
			t.Fatalf("%q leads to %d (%v), not %d", c, got, ok, row)
		}
	}
}

func TestRowsBeyondSixLettersStillWork(t *testing.T) {
	s := trackcode.New("x")
	for _, row := range []int64{1<<30 - 1, 1 << 30, 1<<30 + 1, 1 << 40, 1<<60 - 1} {
		if got, ok := s.Row(s.Code(row)); !ok || got != row {
			t.Errorf("row %d came back as %d (%v)", row, got, ok)
		}
	}
	for _, row := range []int64{0, -1, 1 << 60} {
		if c := s.Code(row); c != "" {
			t.Errorf("row %d has the code %q", row, c)
		}
	}
}

func TestATypedCodeIsForgivingAndNonsenseIsRefused(t *testing.T) {
	s := trackcode.New("x")
	c := s.Code(7)
	for _, typed := range []string{strings.ToLower(c), " #" + c + " ", c[:3] + "-" + c[3:]} {
		if got, ok := s.Row(typed); !ok || got != 7 {
			t.Errorf("%q → %d (%v)", typed, got, ok)
		}
	}
	for _, typed := range []string{"", "7", "ABC", "O0O0O0", "کد", strings.Repeat("Z", 13)} {
		if got, ok := s.Row(typed); ok {
			t.Errorf("%q was taken as row %d", typed, got)
		}
	}
}

func TestSpacesDoNotShareCodes(t *testing.T) {
	a, b := trackcode.New("inst_A"), trackcode.New("inst_B")
	same := 0
	for row := int64(1); row <= 100; row++ {
		if a.Code(row) == b.Code(row) {
			same++
		}
	}
	if same > 1 {
		t.Fatalf("%d of 100 rows have the same code in both", same)
	}
}
