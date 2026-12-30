package natsroles_test

import (
	"slices"
	"strings"
	"testing"
)

// A subject somebody may ask but nobody may hear is a feature that is silently
// dead in production.
func TestEveryServiceSubjectSomeoneAsksHasSomeoneToAnswer(t *testing.T) {
	var heard []string
	for _, r := range allRoles(t) {
		for _, s := range r.Subscribe {
			heard = append(heard, strings.Fields(s)[0])
		}
	}
	for _, r := range allRoles(t) {
		for _, s := range r.Publish {
			if strings.HasPrefix(s, "svc.v1.") && !strings.ContainsAny(s, "*>") && !slices.Contains(heard, s) {
				t.Errorf("%s asks %s and no role hears it", r.Name, s)
			}
		}
	}
}
