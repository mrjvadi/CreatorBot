package creatorv1

import (
	"strings"
	"testing"
)

func TestVersionAdminSubjectsAreAdminSubjects(t *testing.T) {
	for _, s := range []string{SubjAdminVersionState, SubjAdminVersionLabel, SubjAdminVersionDelete, SubjAdminPlanVersion} {
		if !strings.HasPrefix(s, Service+".admin.") || strings.ContainsAny(s, "*> ") {
			t.Errorf("%s is not a plain admin subject", s)
		}
	}
}

func TestVersionAdminCommandsNeedACallerKeyAndOperator(t *testing.T) {
	ok := SetVersionState{Caller: panelCaller, Key: "k", VersionID: "v", State: VersionDev, By: "user:1"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]SetVersionState{
		"no key":    {Caller: panelCaller, VersionID: "v", State: VersionDev, By: "x"},
		"no by":     {Caller: panelCaller, Key: "k", VersionID: "v", State: VersionDev},
		"bad state": {Caller: panelCaller, Key: "k", VersionID: "v", State: "gone", By: "x"},
		"no reason": {Caller: panelCaller, Key: "k", VersionID: "v", State: VersionWithdrawn, By: "x"},
		"long":      {Caller: panelCaller, Key: "k", VersionID: "v", State: VersionWithdrawn, Reason: strings.Repeat("x", 201), By: "x"},
		"no caller": {Key: "k", VersionID: "v", State: VersionDev, By: "x"},
	} {
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if (SetVersionLabel{Caller: panelCaller, Key: "k", VersionID: "v", Label: "1.2", By: "x"}).Validate() == nil {
		t.Error("a two-part label")
	}
	if (MovePlanVersion{Caller: panelCaller, Key: "k", PlanID: "p", By: "x"}).Validate() == nil {
		t.Error("a move with no version")
	}
	for _, l := range []string{"1.2.3", "10.0.1-rc.1", "1.2.3.4"} {
		if !ValidLabel(l) {
			t.Errorf("%q refused", l)
		}
	}
}
