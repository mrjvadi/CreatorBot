package featurecover

import (
	"fmt"
	"slices"
	"testing"

	"github.com/mrjvadi/products/kit/features"
)

// Map ties every surface to its feature, or to the reason it has no switch.
type Map struct {
	Features map[string][]string // feature key: its surfaces
	Exempt   map[string][]string // reason: surfaces without a switch
}

// Problems lists what is wrong with m for the surfaces found: one in neither
// list, one in the list that no longer exists, an unknown feature key, or an
// exemption without a reason.
func Problems(c features.Catalogue, found []string, m Map) []string {
	var out []string
	listed := map[string]bool{}
	list := func(surfaces []string) {
		for _, s := range surfaces {
			listed[s] = true
			if !slices.Contains(found, s) {
				out = append(out, "listed but not in the code: "+s)
			}
		}
	}
	for key, surfaces := range m.Features {
		if _, ok := c.Find(key); !ok {
			out = append(out, "not a feature: "+key)
		}
		list(surfaces)
	}
	for reason, surfaces := range m.Exempt {
		if len(reason) < 10 {
			out = append(out, fmt.Sprintf("an exemption needs its reason: %q", reason))
		}
		list(surfaces)
	}
	for _, s := range found {
		if !listed[s] {
			out = append(out, "no switch and no exemption: "+s)
		}
	}
	slices.Sort(out)
	return out
}

// Check scans src and fails the test for every problem.
func Check(t testing.TB, c features.Catalogue, src Source, m Map) {
	t.Helper()
	found, err := Scan(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range Problems(c, found, m) {
		t.Error(p)
	}
}
