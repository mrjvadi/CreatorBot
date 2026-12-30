package panelv1

import (
	"strings"
	"testing"
)

func TestResolveRequestLimits(t *testing.T) {
	if (ResolveRequest{Keys: []string{"currency.usd"}}).Validate() != nil {
		t.Fatal("a normal request must pass")
	}
	many := make([]string, MaxKeysPerRequest+1)
	for i := range many {
		many[i] = "a.b"
	}
	for name, r := range map[string]ResolveRequest{
		"empty": {}, "too many": {Keys: many}, "blank": {Keys: []string{" "}}, "long": {Keys: []string{strings.Repeat("a", MaxKeyLen+1)}},
	} {
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if (ResolveRequest{Keys: many[:MaxKeysPerRequest]}).Validate() != nil {
		t.Error("exactly the maximum must pass")
	}
}

func TestSubjectAndQueueAreStable(t *testing.T) {
	if SubjKeysResolve != "svc.v1.panel.keys.resolve" || SubjQueue != "panel" {
		t.Fatalf("%s %s: roles and bots depend on these", SubjKeysResolve, SubjQueue)
	}
}
