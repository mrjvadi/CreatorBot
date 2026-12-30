package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

const pendingDir = ".reconfigure"

// pending is a reconfigure that removed the old container and has not yet
// created the new one. It is a file, like a tombstone, so that an interrupted
// swap survives a restart (DESIGN.md §۵, §۱۴). It holds the whole spec,
// secrets in env included: the file is 0600 under DataRoot, the same trust
// boundary as the data directory, and is never logged.
type pending struct {
	Instance  string       `json:"instance"`
	Key       string       `json:"key"`
	PublicURL string       `json:"public_url"`
	Spec      runtime.Spec `json:"spec"`
}

func (a *Agent) pendingPath(inst string) string {
	return filepath.Join(a.cfg.DataRoot, pendingDir, LocalName(inst)+".json")
}

func (a *Agent) writePending(p pending) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeAtomic(a.pendingPath(p.Instance), body)
}

// readPending returns the pending reconfigure of inst, if a valid file exists.
func (a *Agent) readPending(inst string) (pending, bool) {
	raw, err := os.ReadFile(a.pendingPath(inst))
	if err != nil {
		return pending{}, false
	}
	var p pending
	if json.Unmarshal(raw, &p) != nil || p.Instance != inst {
		return pending{}, false
	}
	return p, true
}

func (a *Agent) removePending(inst string) { _ = os.Remove(a.pendingPath(inst)) }

// pendingList names the instances that have a pending file.
func (a *Agent) pendingList() []string {
	entries, err := os.ReadDir(filepath.Join(a.cfg.DataRoot, pendingDir))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(a.cfg.DataRoot, pendingDir, e.Name()))
		if err != nil {
			continue
		}
		var p pending
		if json.Unmarshal(raw, &p) != nil || !instanceRE.MatchString(p.Instance) || LocalName(p.Instance)+".json" != e.Name() {
			continue
		}
		out = append(out, p.Instance)
	}
	return out
}

// pendingStatus is what an instance with a pending file and no container
// reports: on its way up while a swap runs, failed otherwise.
func (a *Agent) pendingStatus(inst string) agentv1.InstanceStatus {
	p, _ := a.readPending(inst)
	out := agentv1.InstanceStatus{Instance: inst, ArtifactRef: p.Spec.Labels[LabelArtifactRef], ObservedAt: a.d.Now()}
	if a.isReconfiguring(inst) {
		out.Observed = agentv1.ObservedProvisioning
		return out
	}
	out.Observed, out.Reason = agentv1.ObservedFailed, StatusReconfigFail
	return out
}

// pendingPass finishes interrupted reconfigures (DESIGN.md §۱۴). A tombstone
// wins; a container that is there means the swap is done (or never started),
// so the file goes; otherwise the create is retried with the restart backoff.
// It reports whether it made a container.
func (a *Agent) pendingPass(ctx context.Context, list []runtime.State) bool {
	made := false
	for _, inst := range a.pendingList() {
		if a.isReconfiguring(inst) {
			continue
		}
		lk := a.lock(inst)
		lk.Lock()
		if a.tombstoned(inst) {
			a.removePending(inst)
			lk.Unlock()
			continue
		}
		st, found, err := a.managed(ctx, inst)
		if err != nil {
			a.log.Warn("reconfigure: inspect failed", "instance", inst, "err", err)
			lk.Unlock()
			continue
		}
		p, ok := a.readPending(inst)
		if !ok {
			lk.Unlock()
			continue
		}
		now := a.d.Now()
		if found {
			if st.Labels[LabelReconfigureKey] == p.Key {
				// The new container is there: the swap finished.
				a.removePending(inst)
			} else if a.backoffDue(inst, now) {
				// The swap never got to remove the old container; creator
				// was told it was accepted, so finish it.
				a.bumpBackoff(inst, now)
				if a.startReconfigure(inst, p.Key, p.PublicURL, st.ID, p.Spec) {
					a.log.Info("resuming interrupted reconfigure", "instance", inst)
				}
			}
			lk.Unlock()
			continue
		}
		if !a.backoffDue(inst, now) {
			lk.Unlock()
			continue
		}
		id, err := a.d.Runtime.Create(ctx, p.Spec)
		a.bumpBackoff(inst, now)
		if err != nil {
			a.log.Warn("reconfigure: retry create failed", "instance", inst, "err", err)
			lk.Unlock()
			continue
		}
		a.removePending(inst)
		if err := a.d.Runtime.Start(ctx, id); err != nil {
			a.log.Warn("reconfigure: start failed", "instance", inst, "err", err)
		}
		a.log.Info("interrupted reconfigure finished", "instance", inst)
		made = true
		lk.Unlock()
	}
	return made
}
