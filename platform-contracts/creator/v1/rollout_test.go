package creatorv1

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var panelCaller = Caller{ServiceID: "panel", ServiceKey: "k"}

func TestRolloutSubjectsAreUniqueAndUnderTheServicePrefix(t *testing.T) {
	subjects := []string{
		SubjAdminVersions, SubjAdminVersionPrepare, SubjAdminRollouts, SubjAdminRollout,
		SubjAdminRolloutStart, SubjAdminRolloutPause, SubjAdminRolloutResume, SubjAdminRolloutAbort,
		SubjAdminInstanceUpgrade, SubjAdminInstanceRollback,
	}
	// Every pre-existing subject too: a new subject must not collide with, or
	// be a prefix-twin of, one that was already there.
	existing := []string{
		SubjCatalog, SubjPurchase, SubjPurchases, SubjInstances, SubjInstance, SubjRenew, SubjRenewalCancel,
		SubjRenewalResume, SubjTopup, SubjTopups, SubjDomainAdd, SubjDomainVerify, SubjDomainRemove, SubjDomainMain,
		SubjDomains, SubjEdgeAllow, SubjEdgeRoute, SubjAdminStats, SubjAdminInstances, SubjAdminPurchases,
		SubjAdminServers, SubjAdminTopups, SubjAdminTopupDecide, SubjAdminSlots, SubjAdminDeposits,
	}
	seen := map[string]bool{}
	for _, s := range existing {
		seen[s] = true
	}
	for _, s := range subjects {
		if !strings.HasPrefix(s, Service+".admin.") {
			t.Errorf("%s is not an operator subject", s)
		}
		if strings.ContainsAny(s, "*> ") {
			t.Errorf("%s holds a wildcard or space", s)
		}
		if seen[s] {
			t.Errorf("%s is declared twice", s)
		}
		seen[s] = true
	}
}

func TestStartRolloutValidate(t *testing.T) {
	good := StartRollout{Caller: panelCaller, Key: "form-1", Product: "uploader", ToVersion: "1.4.0", By: "operator:1"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	withFrom := good
	withFrom.FromVersion, withFrom.BatchSize = "1.3.0", MaxRolloutBatch
	if err := withFrom.Validate(); err != nil {
		t.Errorf("a from-version and the largest batch were refused: %v", err)
	}
	for name, mut := range map[string]func(*StartRollout){
		"no caller":  func(r *StartRollout) { r.Caller = Caller{} },
		"no key":     func(r *StartRollout) { r.Key = "" },
		"no product": func(r *StartRollout) { r.Product = "" },
		"no target":  func(r *StartRollout) { r.ToVersion = "" },
		"same":       func(r *StartRollout) { r.FromVersion = r.ToVersion },
		"batch neg":  func(r *StartRollout) { r.BatchSize = -1 },
		"batch big":  func(r *StartRollout) { r.BatchSize = MaxRolloutBatch + 1 },
		"no by":      func(r *StartRollout) { r.By = "  " },
	} {
		r := good
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRolloutActionAndInstanceCommandsValidate(t *testing.T) {
	if err := (RolloutAction{Caller: panelCaller, Rollout: "r1", By: "op"}).Validate(); err != nil {
		t.Error(err)
	}
	for name, r := range map[string]RolloutAction{
		"no rollout": {Caller: panelCaller, By: "op"},
		"no by":      {Caller: panelCaller, Rollout: "r1"},
		"no caller":  {Rollout: "r1", By: "op"},
		"long note":  {Caller: panelCaller, Rollout: "r1", By: "op", Note: strings.Repeat("x", 201)},
	} {
		if r.Validate() == nil {
			t.Errorf("action %s: accepted", name)
		}
	}

	if err := (UpgradeInstance{Caller: panelCaller, Key: "k", Instance: "i", ToVersion: "1.4.0", By: "op"}).Validate(); err != nil {
		t.Error(err)
	}
	for name, r := range map[string]UpgradeInstance{
		"no key":      {Caller: panelCaller, Instance: "i", ToVersion: "1", By: "op"},
		"no instance": {Caller: panelCaller, Key: "k", ToVersion: "1", By: "op"},
		"no target":   {Caller: panelCaller, Key: "k", Instance: "i", By: "op"},
		"no by":       {Caller: panelCaller, Key: "k", Instance: "i", ToVersion: "1"},
	} {
		if r.Validate() == nil {
			t.Errorf("upgrade %s: accepted", name)
		}
	}

	if err := (RollbackInstance{Caller: panelCaller, Key: "k", Instance: "i", By: "op"}).Validate(); err != nil {
		t.Error(err)
	}
	for name, r := range map[string]RollbackInstance{
		"no key":      {Caller: panelCaller, Instance: "i", By: "op"},
		"no instance": {Caller: panelCaller, Key: "k", By: "op"},
		"no by":       {Caller: panelCaller, Key: "k", Instance: "i"},
	} {
		if r.Validate() == nil {
			t.Errorf("rollback %s: accepted", name)
		}
	}

	if err := (PrepareVersion{Caller: panelCaller, Key: "k", Product: "uploader", Version: "1.4.0", By: "op"}).Validate(); err != nil {
		t.Error(err)
	}
	if (PrepareVersion{Caller: panelCaller, Key: "k", Product: "uploader", By: "op"}).Validate() == nil {
		t.Error("prepare without a version accepted")
	}
}

func TestRolloutStateAndItemStateFinality(t *testing.T) {
	for s, want := range map[RolloutState]bool{
		RolloutRunning: false, RolloutPaused: false, RolloutCompleted: true, RolloutAborted: true, RolloutStopped: true,
		"something_new": false, // an unknown state is "not finished": the safe reading for a poller
	} {
		if s.Finished() != want {
			t.Errorf("rollout state %q finished=%v", s, s.Finished())
		}
	}
	for s, want := range map[ItemState]bool{
		ItemPending: false, ItemUpgrading: false, ItemDone: true, ItemRolledBack: true, ItemFailed: true, ItemSkipped: true,
		"something_new": false,
	} {
		if s.Final() != want {
			t.Errorf("item state %q final=%v", s, s.Final())
		}
	}
}

func TestRolloutWireNames(t *testing.T) {
	now := time.Now()
	b, err := json.Marshal(RolloutDetail{
		Rollout: Rollout{
			ID: "r1", Kind: RolloutFleet, Product: "uploader", ToVersion: "1.4.0", BatchSize: 2,
			State: RolloutPaused, PausedBy: PausedByFailure, PauseNote: "inst:1: unhealthy",
			Counts: RolloutCounts{Total: 3, RolledBack: 1, Pending: 2}, CreatedAt: now, UpdatedAt: now,
		},
		Items: []RolloutItem{{Instance: "inst:1", FromVersion: "1.3.0", ToVersion: "1.4.0", State: ItemRolledBack, Reason: "unhealthy", Attempt: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"kind":"fleet"`, `"state":"paused"`, `"paused_by":"failure"`, `"batch_size":2`, `"rolled_back":1`,
		`"to_version":"1.4.0"`, `"items_total"`, `"attempt":1`, `"include_grace"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("rollout wire lacks %s: %s", want, b)
		}
	}

	// Additive on Instance: an operator view without any upgrade omits the
	// new fields, so an older consumer sees exactly what it saw before.
	b, _ = json.Marshal(Instance{ID: "i", Version: "1.3.0", PlanVersion: "1.4.0"})
	for _, absent := range []string{`"upgrade"`, `"prev_version"`} {
		if strings.Contains(string(b), absent) {
			t.Errorf("a never-upgraded instance carries %s: %s", absent, b)
		}
	}
	b, _ = json.Marshal(Instance{ID: "i", PrevVersion: "1.3.0", Upgrade: &InstanceUpgrade{Rollout: "r", Kind: RolloutRenewal, State: ItemFailed, Target: "1.4.0", Reason: "unhealthy", At: now}})
	for _, want := range []string{`"prev_version":"1.3.0"`, `"upgrade":{`, `"kind":"renewal"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("instance wire lacks %s: %s", want, b)
		}
	}
}

func TestRolloutReasonsAreStableWords(t *testing.T) {
	for _, p := range [][2]string{
		{ReasonRolloutActive, "rollout_active"}, {ReasonNothingToUpgrade, "nothing_to_upgrade"},
		{ReasonVersionNotReleased, "version_not_released"}, {ReasonWrongProduct, "wrong_product"},
		{ReasonDowngradeRefused, "downgrade_refused"}, {ReasonRollbackFloor, "rollback_floor"},
		{ReasonNoPreviousVersion, "no_previous_version"}, {ReasonInstanceUpgrading, "instance_upgrading"},
		{ReasonInstanceNotRunning, "instance_not_running"}, {ReasonRolloutFinished, "rollout_finished"},
		{ReasonRolloutNotPaused, "rollout_not_paused"},
		{ItemReasonAlreadyCurrent, "already_current"}, {ItemReasonNotRunning, "not_running"},
		{ItemReasonAgentSilent, "agent_silent"}, {ItemReasonServerUnreachable, "server_unreachable"},
		{ItemReasonImageMissing, "image_not_on_server"},
		{ItemReasonWaitingServer, "waiting_server"}, {ItemReasonWaitingImage, "waiting_image"}, {ItemReasonWaitingMigration, "waiting_migration"}, {ItemReasonMigrationFailed, "migration_failed"},
	} {
		if p[0] != p[1] {
			t.Errorf("reason %q changed to %q", p[1], p[0])
		}
	}
}
