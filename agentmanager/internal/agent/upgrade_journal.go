package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

const upgradeDir = ".upgrade"

// upgradeJournal is the durable record of one upgrade (UPGRADE.md §2.3): the
// intent, the report and the recipe in one file per instance.
//
// It is written before every step it describes, so it always says what the
// agent was about to do, never what it did; recovery therefore looks at the
// engine (what containers are really there) and uses the journal only for the
// intent. The file is also the report: phase "done" stays until the next
// upgrade or the teardown, and Tick publishes it as InstanceStatus.Upgrade.
//
// It holds the whole spec of the new container, env included: the file is
// 0600 under DataRoot, the same trust boundary as the data directory
// (pending.go), and is never logged.
type upgradeJournal struct {
	agentv1.UpgradeStatus

	Instance         string `json:"instance"`
	PrevLocalImage   string `json:"prev_local_image"`
	TargetLocalImage string `json:"target_local_image"`
	PrevWasHealthy   bool   `json:"prev_was_healthy"`
	MonitorSeconds   int    `json:"monitor_seconds"`

	// VerifyFrom is when the new container was started and Deadline when the
	// health window ends; both are zero before the container is started.
	VerifyFrom time.Time `json:"verify_from,omitempty"`
	Deadline   time.Time `json:"deadline,omitempty"`

	Spec runtime.Spec `json:"spec"`
}

func (j upgradeJournal) open() bool { return j.Phase != agentv1.UpgradeDone }

func (a *Agent) journalPath(inst string) string {
	return filepath.Join(a.cfg.DataRoot, upgradeDir, LocalName(inst)+".json")
}

// writeJournal stamps the time and writes the file atomically (temp, fsync,
// rename; writeAtomic).
func (a *Agent) writeJournal(j *upgradeJournal) error {
	j.At = a.d.Now().UTC()
	body, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return writeAtomic(a.journalPath(j.Instance), body)
}

// readJournal returns the journal of inst, if a valid file exists.
func (a *Agent) readJournal(inst string) (upgradeJournal, bool) {
	raw, err := os.ReadFile(a.journalPath(inst))
	if err != nil {
		return upgradeJournal{}, false
	}
	var j upgradeJournal
	if json.Unmarshal(raw, &j) != nil || j.Instance != inst {
		return upgradeJournal{}, false
	}
	return j, true
}

func (a *Agent) removeJournal(inst string) { _ = os.Remove(a.journalPath(inst)) }

// journalList names the instances that have a journal.
func (a *Agent) journalList() []string {
	entries, err := os.ReadDir(filepath.Join(a.cfg.DataRoot, upgradeDir))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(a.cfg.DataRoot, upgradeDir, e.Name()))
		if err != nil {
			continue
		}
		var j upgradeJournal
		if json.Unmarshal(raw, &j) != nil || !instanceRE.MatchString(j.Instance) || LocalName(j.Instance)+".json" != e.Name() {
			continue
		}
		out = append(out, j.Instance)
	}
	return out
}

// upgradeOpen reports whether inst has an upgrade that has not ended. While
// it does, Tick leaves the instance's container alone (UPGRADE.md §2.6,
// invariant 4): restarting the old container there would put two processes
// on one bot token.
func (a *Agent) upgradeOpen(inst string) bool {
	j, ok := a.readJournal(inst)
	return ok && j.open()
}

// upgradeStatus is the journal as the contract's report.
func (a *Agent) upgradeStatus(inst string) *agentv1.UpgradeStatus {
	j, ok := a.readJournal(inst)
	if !ok {
		return nil
	}
	u := j.UpgradeStatus
	return &u
}

// upgradeOnly is what an instance with a journal and no container at its own
// name reports: on its way up while the upgrade runs, failed when it ended
// with nothing left to run.
func (a *Agent) upgradeOnly(inst string) (agentv1.InstanceStatus, bool) {
	j, ok := a.readJournal(inst)
	if !ok {
		return agentv1.InstanceStatus{}, false
	}
	u := j.UpgradeStatus
	out := agentv1.InstanceStatus{Instance: inst, ArtifactRef: j.Previous, Upgrade: &u, ObservedAt: a.d.Now()}
	if j.open() {
		out.Observed = agentv1.ObservedProvisioning
		return out, true
	}
	out.Observed, out.Reason = agentv1.ObservedFailed, j.Reason
	return out, true
}
