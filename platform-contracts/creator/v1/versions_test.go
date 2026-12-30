package creatorv1

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestVersionSubjectsAreCustomerSubjectsAndDoNotCollide(t *testing.T) {
	existing := []string{
		SubjCatalog, SubjPurchase, SubjPurchases, SubjInstances, SubjInstance, SubjRenew, SubjRenewalCancel,
		SubjRenewalResume, SubjTopup, SubjTopups, SubjDomainAdd, SubjDomainVerify, SubjDomainRemove, SubjDomainMain,
		SubjDomains, SubjEdgeAllow, SubjEdgeRoute, SubjAdminStats, SubjAdminInstances, SubjAdminPurchases,
		SubjAdminServers, SubjAdminTopups, SubjAdminTopupDecide, SubjAdminSlots, SubjAdminDeposits,
		SubjAdminVersions, SubjAdminVersionPrepare, SubjAdminRollouts, SubjAdminRollout, SubjAdminRolloutStart,
		SubjAdminRolloutPause, SubjAdminRolloutResume, SubjAdminRolloutAbort, SubjAdminInstanceUpgrade,
		SubjAdminInstanceRollback,
	}
	seen := map[string]bool{}
	for _, s := range existing {
		seen[s] = true
	}
	for _, s := range []string{SubjInstanceVersions, SubjInstanceVersionSet} {
		if !strings.HasPrefix(s, Service+".instance.") || strings.Contains(s, ".admin.") {
			t.Errorf("%s is not a customer subject", s)
		}
		if strings.ContainsAny(s, "*> ") || seen[s] {
			t.Errorf("%s holds a wildcard or collides", s)
		}
		seen[s] = true
	}
}

func TestVersionReasonsAreDistinct(t *testing.T) {
	reasons := []string{
		ReasonSameVersion, ReasonBelowSecurityFloor, ReasonBelowSchemaFloor, ReasonNotPreparedOnServer,
		ReasonChangeInProgress, ReasonDailyLimit, ReasonNotOwner, ReasonUnknownVersion,
		ReasonInstanceNotRunning, ReasonNotSecurity,
	}
	seen := map[string]bool{}
	for _, r := range reasons {
		if r == "" || seen[r] {
			t.Errorf("reason %q is empty or repeated", r)
		}
		seen[r] = true
	}
}

func TestSetInstanceVersionValidate(t *testing.T) {
	ok := SetInstanceVersion{Caller: panelCaller, User: "user:7", Instance: "inst_1", VersionID: "ver_1", Key: "k"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	for name, mut := range map[string]func(*SetInstanceVersion){
		"no caller":  func(r *SetInstanceVersion) { r.Caller = Caller{} },
		"bad user":   func(r *SetInstanceVersion) { r.User = "7" },
		"no inst":    func(r *SetInstanceVersion) { r.Instance = "" },
		"no version": func(r *SetInstanceVersion) { r.VersionID = "" },
		"no key":     func(r *SetInstanceVersion) { r.Key = "" },
		"long key":   func(r *SetInstanceVersion) { r.Key = strings.Repeat("k", 201) },
	} {
		r := ok
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInstanceVersionsRoundTrip(t *testing.T) {
	now := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	in := InstanceVersions{
		Instance: "inst_1", Product: "uploader", ProductTitle: "Uploader",
		Current:     VersionRef{ID: "v2", Version: "1.1.0"},
		InFlight:    &VersionChange{Rollout: "ro_1", Kind: RolloutCustomer, From: VersionRef{ID: "v2"}, To: VersionRef{ID: "v1"}, Downgrade: true, State: ItemUpgrading, StartedAt: now},
		ChangesUsed: 1, ChangesLimit: 5, SecurityFloor: "1.0.0",
		Versions: []VersionOption{{VersionRef: VersionRef{ID: "v1", Version: "1.0.0", Security: true, Notes: "fix"}, Downgrade: true, Reason: ReasonChangeInProgress}},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	// The embedded VersionRef is flat on the wire: consumers read "id" and
	// "version" on an option, not a nested object.
	if !strings.Contains(string(b), `"versions":[{"id":"v1","version":"1.0.0"`) {
		t.Fatalf("option is not flat: %s", b)
	}
	var out InstanceVersions
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.InFlight == nil || out.InFlight.Kind != RolloutCustomer || !out.Versions[0].Security || out.Versions[0].Reason != ReasonChangeInProgress {
		t.Fatalf("round trip lost something: %+v", out)
	}
	// A reply with no in-flight change omits the field.
	b, _ = json.Marshal(InstanceVersions{Versions: []VersionOption{}})
	if strings.Contains(string(b), "in_flight") || strings.Contains(string(b), `"last"`) {
		t.Fatalf("absent change is serialised: %s", b)
	}
}
