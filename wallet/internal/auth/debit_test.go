package auth

import "testing"

func TestDefaultDebitPolicyFollowsTheRealCallSites(t *testing.T) {
	p := DefaultDebitPolicy()
	for _, c := range []struct {
		svc, kind, id string
		want          bool
	}{
		{"creator", "user", "900", true},
		{"creator", "system", "treasury", true},
		{"creator", "external", "ton", true}, // deposits come from chain:ton
		{"creator", "external", "other", false},
		{"ads", "external", "ton", false}, // only creator credits deposits
		{"creator", "system", "ads", false},
		{"creator", "system", "revenue", false},
		{"ads", "user", "900", true},
		{"ads", "system", "ads", true},
		{"ads", "system", "treasury", false}, // only creator may debit the treasury
		{"ads", "system", "revenue", false},
		{"panel", "user", "900", false}, // unknown service: nothing
		{"aigate", "user", "900", true},
		{"aigate", "system", "treasury", false},
		{"aigate", "system", "revenue", false},
		{"aigate", "external", "ton", false},
		{"bot_abc", "user", "900", false},
		{"uploader", "system", "treasury", false},
		{"", "user", "1", false},
	} {
		if got := p.MayDebit(c.svc, c.kind, c.id); got != c.want {
			t.Errorf("%s debiting %s:%s = %v, want %v", c.svc, c.kind, c.id, got, c.want)
		}
	}
}

func TestNilAndEmptyPoliciesAllowNothing(t *testing.T) {
	var nilp *DebitPolicy
	if nilp.MayDebit("creator", "user", "1") {
		t.Fatal("a nil policy allowed a debit")
	}
	p, err := ParseDebitPolicy("")
	if err != nil || p.MayDebit("creator", "user", "1") {
		t.Fatalf("empty policy: %v", err)
	}
}

func TestADebitPolicyFromTheEnvironmentReplacesTheDefaults(t *testing.T) {
	p, err := ParseDebitPolicy(" shop = user:* , system:shop ; ")
	if err != nil {
		t.Fatal(err)
	}
	if !p.MayDebit("shop", "user", "7") || !p.MayDebit("shop", "system", "shop") || p.MayDebit("shop", "system", "shop2") {
		t.Fatal("rule matching is wrong")
	}
	if p.MayDebit("creator", "user", "7") {
		t.Fatal("defaults leaked into an explicit policy")
	}
}

func TestMalformedDebitPoliciesAreRefused(t *testing.T) {
	for _, bad := range []string{"creator", "=user:*", "creator=*", "creator=treasury"} {
		if _, err := ParseDebitPolicy(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
