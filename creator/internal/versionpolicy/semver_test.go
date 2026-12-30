package versionpolicy

import "testing"

func TestAFixStaysInsideItsLine(t *testing.T) {
	for _, c := range []struct {
		fix, running string
		want         bool
	}{
		{"0.3.2", "0.3.1", true},
		{"0.3.10", "0.3.9", true},
		{"0.3.2", "0.3.2-rc.1", true},
		{"0.3.2", "0.3.2", false},
		{"0.3.2", "0.3.3", false},
		{"0.3.2", "0.4.0", false},
		{"0.3.2", "0.2.9", false},
		{"0.3.2", "1.3.1", false},
		{"0.3.2", "dev-next", false},
		{"0.3.2", "0.3", false},
		{"0.3.2-rc.1", "0.3.1", false},
		{"nightly", "0.3.1", false},
	} {
		if got := Covers(c.fix, c.running); got != c.want {
			t.Errorf("Covers(%q, %q) = %v", c.fix, c.running, got)
		}
	}
	if Line("1.4.0") != "1.4" || Line("x") != "" || FixLabel("1.4.0-rc.1") || !FixLabel("1.4.0") {
		t.Error("line or label parsing")
	}
}
