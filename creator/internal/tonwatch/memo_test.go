package tonwatch

import (
	"testing"
	"time"
)

const shortMemo = "TP-7K3Q9MXA"

func TestCandidatesTable(t *testing.T) {
	cases := []struct {
		name, comment string
		match         bool // shortMemo among the candidates
	}{
		{"exact", "TP-7K3Q9MXA", true},
		{"lowercase", "tp-7k3q9mxa", true},
		{"spaces", " TP - 7K3Q 9MXA ", true},
		{"dashes", "TP-7K3Q-9MXA", true},
		{"underscores", "tp_7k3q_9mxa", true},
		{"no prefix", "7K3Q9MXA", true},
		{"no prefix lower spaced", "7k3q 9mxa", true},
		{"surrounding text", "pay TP-7K3Q9MXA please, thanks", true},
		{"text before no prefix", "hello 7K3Q-9MXA bye", true},
		{"prefix no dash", "TP7K3Q9MXA", true},
		{"wrong code", "TP-7K3Q9MXB", false},
		{"too short", "TP-7K3Q9MX", false},
		{"empty", "", false},
		{"words only", "thanks for the bot", false},
	}
	for _, c := range cases {
		got := Candidates(c.comment)
		has := false
		for _, g := range got {
			if g == shortMemo {
				has = true
			}
		}
		if has != c.match {
			t.Errorf("%s: %q -> %v, want match=%v", c.name, c.comment, got, c.match)
		}
	}
}

func TestCrockfordEquivalences(t *testing.T) {
	// Stored code with 0 and 1: the payer types O, I or L instead.
	want := "TP-01100110"
	for _, c := range []string{"TP-0110 0110", "TP-OIL0 0LI0", "tp-oi1o-0l10", "OILO0LIO"} {
		found := false
		for _, g := range Candidates(c) {
			if g == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%q -> %v, want to include %s", c, Candidates(c), want)
		}
	}
	if Normalize("o i-L _x") != "011X" {
		t.Fatalf("Normalize: %q", Normalize("o i-L _x"))
	}
}

func TestCandidatesBoundedAndAlphabetOnly(t *testing.T) {
	long := ""
	for i := 0; i < 500; i++ {
		long += "ABCDEFGH "
	}
	if got := Candidates(long); len(got) > maxCandidates {
		t.Fatalf("%d candidates", len(got))
	}
	for _, g := range Candidates("TP-UUUUUUUU") { // U is not in the alphabet
		t.Fatalf("U accepted: %s", g)
	}
}

func TestShortMemoCreditsAndWrongCodeDoesNot(t *testing.T) {
	r := newRig(t)
	r.l.add(7, shortMemo, ton1, time.Hour*2)
	r.l.add(8, "TP-AAAAAAAA", ton1, time.Hour*2)
	ok := r.chain.send(100, ton1, "my topup: tp 7k3q-9mxa thanks", nil)
	wrong := r.chain.send(101, ton1, "TP-7K3Q9MXB", nil)
	both := r.chain.send(102, ton1, "TP-7K3Q9MXA and TP-AAAAAAAA", nil) // ambiguous
	r.poll()
	if r.outcome(ok) != OutcomeCredited || r.l.credited[7] != 1 {
		t.Fatalf("outcome %q credited %v", r.outcome(ok), r.l.credited)
	}
	if r.outcome(wrong) != OutcomeUnknownMemo || r.outcome(both) != OutcomeUnknownMemo || r.l.credited[8] != 0 {
		t.Fatalf("wrong %q ambiguous %q credited %v", r.outcome(wrong), r.outcome(both), r.l.credited)
	}
}

func TestLegacyUUIDMemoStillMatchesExactly(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	h := r.chain.send(100, ton1, "TP-3F2B8C1E-5D4A-4E6F-9A7B-0C1D2E3F4A5B", nil)
	r.poll()
	if r.outcome(h) != OutcomeCredited {
		t.Fatalf("outcome %q", r.outcome(h))
	}
}
