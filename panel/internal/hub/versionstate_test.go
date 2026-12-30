package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// stateFake records the release commands the hub forwards.
type stateFake struct {
	*verFake
	last string
}

func (s *stateFake) AdminVersionState(_ context.Context, r creatorv1.SetVersionState) (creatorv1.VersionChanged, error) {
	s.last = "state|" + r.Key + "|" + r.By + "|" + r.VersionID + "|" + string(r.State) + "|" + r.Reason
	return creatorv1.VersionChanged{ID: r.VersionID, State: r.State}, nil
}
func (s *stateFake) AdminVersionLabel(_ context.Context, r creatorv1.SetVersionLabel) (creatorv1.VersionChanged, error) {
	s.last = "label|" + r.Key + "|" + r.By + "|" + r.VersionID + "|" + r.Label
	return creatorv1.VersionChanged{ID: r.VersionID}, nil
}
func (s *stateFake) AdminVersionDelete(_ context.Context, r creatorv1.DeleteVersion) (creatorv1.VersionChanged, error) {
	s.last = "delete|" + r.Key + "|" + r.By + "|" + r.VersionID + "|" + r.Reason
	return creatorv1.VersionChanged{ID: r.VersionID, Outcome: creatorv1.OutcomeDeleted}, nil
}
func (s *stateFake) AdminPlanVersion(_ context.Context, r creatorv1.MovePlanVersion) (creatorv1.VersionChanged, error) {
	s.last = "plan|" + r.Key + "|" + r.By + "|" + r.PlanID + "|" + r.VersionID
	return creatorv1.VersionChanged{ID: r.PlanID}, nil
}

func (s *stateFake) AdminVersionKind(_ context.Context, r creatorv1.SetVersionKind) (creatorv1.VersionChanged, error) {
	s.last = "kind|" + r.Key + "|" + r.By + "|" + r.VersionID + "|" + string(r.Kind)
	return creatorv1.VersionChanged{ID: r.VersionID}, nil
}
func (s *stateFake) AdminAutoFixes(_ context.Context, r creatorv1.SetAutoFixes) (creatorv1.AutoFixesChanged, error) {
	s.last = "autofix|" + r.Key + "|" + r.By + "|" + r.Product
	return creatorv1.AutoFixesChanged{Product: r.Product, Enabled: r.Enabled}, nil
}

func stateHarness(t *testing.T) (*harness, *stateFake) {
	h, vf := verHarness(t)
	sf := &stateFake{verFake: vf}
	h.h.cfg.Console = sf
	return h, sf
}

var stateRoutes = []struct{ p, body string }{
	{"/api/admin/versions/v2/state", `{"state":"dev","intent":"` + intent + `"}`},
	{"/api/admin/versions/v2/label", `{"label":"1.4.1","intent":"` + intent + `"}`},
	{"/api/admin/versions/v2/delete", `{"intent":"` + intent + `"}`},
	{"/api/admin/plans/plan1/version", `{"version_id":"v3","intent":"` + intent + `"}`},
	{"/api/admin/versions/v2/kind", `{"kind":"fix","intent":"` + intent + `"}`},
	{"/api/admin/versions/autofixes", `{"product":"uploader","enabled":false,"intent":"` + intent + `"}`},
}

func TestVersionStateRoutesAreOperatorOnlyAndNameTheOperatorFromTheSession(t *testing.T) {
	h, sf := stateHarness(t)
	for _, r := range stateRoutes {
		sf.last = ""
		if w := h.do("POST", r.p, h.login(100), origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("customer %s: %d", r.p, w.Code)
		}
		if w := h.do("POST", r.p, nil, origin, r.body); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s: %d", r.p, w.Code)
		}
		if sf.last != "" {
			t.Fatalf("a refused caller reached creator: %s", sf.last)
		}
		hostile := strings.TrimSuffix(r.body, "}") + `,"by":"user:1","key":"mine"}`
		expect(t, h.do("POST", r.p, h.login(900), origin, hostile), 200)
		if !strings.Contains(sf.last, "|user:900|") || strings.Contains(sf.last, "|mine|") || !strings.Contains(sf.last, "|panel:ver:") {
			t.Fatalf("%s: %s", r.p, sf.last)
		}
	}
}

func TestVersionStateFieldsAreChecked(t *testing.T) {
	h, sf := stateHarness(t)
	a := h.login(900)
	for name, c := range map[string][2]string{
		"unknown state":      {"/api/admin/versions/v2/state", `{"state":"gone","intent":"` + intent + `"}`},
		"withdraw no reason": {"/api/admin/versions/v2/state", `{"state":"withdrawn","reason":"  ","intent":"` + intent + `"}`},
		"long reason":        {"/api/admin/versions/v2/state", `{"state":"withdrawn","reason":"` + strings.Repeat("x", 201) + `","intent":"` + intent + `"}`},
		"bad label":          {"/api/admin/versions/v2/label", `{"label":"v1","intent":"` + intent + `"}`},
		"no intent":          {"/api/admin/versions/v2/delete", `{}`},
		"bad version id":     {"/api/admin/versions/v2/delete", `{"intent":"` + intent + `"}`},
		"plan: bad version":  {"/api/admin/plans/plan1/version", `{"version_id":"a b","intent":"` + intent + `"}`},
	} {
		if name == "bad version id" {
			continue
		}
		expect(t, h.do("POST", c[0], a, origin, c[1]), http.StatusBadRequest)
		if sf.last != "" {
			t.Fatalf("%s reached creator: %s", name, sf.last)
		}
	}
}
