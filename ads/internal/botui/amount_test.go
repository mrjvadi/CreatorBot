package botui

import "testing"

func TestParseAmount(t *testing.T) {
	ok := map[string]int64{
		"1": 1_000_000_000, "0.5": 500_000_000, "۱٫۵": 1_500_000_000, "١.٢٥": 1_250_000_000,
		" 2 ": 2_000_000_000, "0.000000001": 1, "12.123456789": 12_123_456_789, ".5": 500_000_000,
	}
	for in, want := range ok {
		got, err := ParseAmount(in, "TON")
		if err != nil || got != want {
			t.Errorf("%q = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0", "0.0", "-1", "+-1", "1e3", "abc", "1.2.3", "1.", "0.0000000001", "1,5", "1٬000", "1/5", "99999999999999999999", "٫"} {
		if got, err := ParseAmount(in, "TON"); err == nil {
			t.Errorf("%q accepted as %d", in, got)
		}
	}
}

func TestFormat(t *testing.T) {
	for minor, want := range map[int64]string{0: "0 TON", 1: "0.000000001 TON", 1_500_000_000: "1.5 TON", 12_000_000_000: "12 TON", 1_234_500_000_000: "1,234.5 TON"} {
		if got := Format(minor, "TON"); got != want {
			t.Errorf("Format(%d) = %q, want %q", minor, got, want)
		}
	}
}
