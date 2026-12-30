package nilopsv1_test

import (
	"strings"
	"testing"

	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
)

func TestSubjectsAreTheBrokersOwn(t *testing.T) {
	all := nilopsv1.AllSubjects()
	if len(all) != 2 {
		t.Fatal(all)
	}
	for _, s := range all {
		if !strings.HasPrefix(s, "svc.v1.nilops.") || strings.ContainsAny(s, "*>") {
			t.Errorf("subject %q", s)
		}
	}
}
