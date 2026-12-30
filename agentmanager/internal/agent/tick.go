package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// instanceOf names the instance a managed container belongs to. The name is
// a hash (LocalName), so only the label can say.
func instanceOf(st runtime.State) string { return st.Labels[LabelInstance] }

// usage counts the managed containers that still count against capacity (no
// tombstone) and the bytes of memory every managed container has reserved. A
// tombstoned one still holds its memory until it is removed.
//
// A job (no instance) takes no capacity, only the memory it holds while it
// runs; the -prev and -failed containers an upgrade keeps are stopped and
// count for neither (UPGRADE.md §2.2).
func (a *Agent) usage(list []runtime.State) (used int, reservedBytes int64) {
	for _, st := range list {
		if isJob(st) {
			if st.Status == "running" || st.Status == "restarting" {
				reservedBytes += st.MemoryBytes
			}
			continue
		}
		if roleOf(st) != "" {
			continue
		}
		reservedBytes += st.MemoryBytes
		if !a.tombstoned(instanceOf(st)) {
			used++
		}
	}
	return used, reservedBytes
}

// memoryFreeMB is the smaller of what the host has and what the operator's
// budget has left (DESIGN.md §8). The budget half exists because a container
// that has just started has not yet used the memory it reserved.
func (a *Agent) memoryFreeMB(list []runtime.State) (int64, error) {
	avail, err := a.d.MemAvailable()
	if err != nil {
		return 0, err
	}
	free := avail
	if a.cfg.MemoryBudgetMB > 0 {
		_, reserved := a.usage(list)
		reservedMB := (reserved + mib - 1) / mib
		if left := a.cfg.MemoryBudgetMB - reservedMB; left < free {
			free = left
		}
	}
	if free < 0 {
		free = 0
	}
	return free, nil
}

// presentImages returns the allowed images that are on the machine, in the
// operator's order.
func (a *Agent) presentImages(images []runtime.Image) []string {
	allowed := a.allowedList()
	out := make([]string, 0, len(allowed))
	seen := map[string]bool{}
	for _, ref := range allowed {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if _, ok := imageID(images, ref); ok {
			out = append(out, ref)
		}
	}
	return out
}

// Tick is one supervision pass (DESIGN.md §6) and returns the heartbeat to
// publish (§8). The caller runs it every TickEvery.
//
// It restarts exited containers that are not in a final state, with an
// exponential backoff kept in memory; it starts the completion of teardowns
// whose container is still there and sweeps data left behind by one whose
// container is already gone.
func (a *Agent) Tick(ctx context.Context) (agentv1.Heartbeat, error) {
	var zero agentv1.Heartbeat
	list, err := a.d.Runtime.List(ctx, LabelManaged, "true")
	if err != nil {
		return zero, a.engineErr("tick", "", err)
	}
	changed := a.pendingPass(ctx, list)
	if a.upgradePass(ctx) {
		changed = true
	}
	if changed {
		// A container was just made or moved; list again so the heartbeat
		// sees it.
		if list, err = a.d.Runtime.List(ctx, LabelManaged, "true"); err != nil {
			return zero, a.engineErr("tick", "", err)
		}
	}
	images, err := a.d.Runtime.Images(ctx)
	if err != nil {
		return zero, a.engineErr("tick", "", err)
	}

	// mains are the containers at an instance's own name; jobs and the
	// -prev/-failed containers of an upgrade are supervised apart.
	present := map[string]bool{}
	var mains []runtime.State
	var mainTombs []bool
	var jobs []runtime.State
	for i := range list {
		st := &list[i]
		if isJob(*st) {
			jobs = append(jobs, *st)
			continue
		}
		inst := instanceOf(*st)
		role := roleOf(*st)
		if !instanceRE.MatchString(inst) || (role == "" && LocalName(inst) != st.Name) {
			a.log.Warn("managed container with an unusable instance label", "container", st.Name)
			mains, mainTombs = append(mains, *st), append(mainTombs, false)
			continue
		}
		present[inst] = true
		tomb := a.tombstoned(inst)
		if tomb {
			a.startFinish(inst)
		}
		if role != "" {
			continue
		}
		mains, mainTombs = append(mains, *st), append(mainTombs, tomb)
		if tomb {
			continue
		}
		switch st.Status {
		case "running":
			a.mu(func() { delete(a.restarts, inst) })
		case "exited", "created":
			if a.isReconfiguring(inst) || a.upgradeOpen(inst) {
				continue
			}
			if _, final := a.finalExit(*st); !final {
				a.restart(ctx, inst, st)
				mains[len(mains)-1] = *st
			}
		}
	}

	a.sweepLeftovers(present)
	a.probeRunning(ctx, mains, mainTombs)
	jobStatuses := a.jobPass(ctx, jobs)

	hb := agentv1.Heartbeat{
		Server:    a.cfg.ServerID,
		Region:    a.cfg.Region,
		Capacity:  a.cfg.Capacity,
		Draining:  a.cfg.Draining,
		Images:    a.presentImages(images),
		Instances: make([]agentv1.InstanceStatus, 0, len(mains)),
		Jobs:      jobStatuses,
		At:        a.d.Now(),
	}
	haveMain := map[string]bool{}
	for i, st := range mains {
		if !mainTombs[i] {
			hb.Used++
		}
		haveMain[instanceOf(st)] = true
		hb.Instances = append(hb.Instances, a.statusOf(ctx, instanceOf(st), st, mainTombs[i], false))
	}
	for _, inst := range a.pendingList() {
		if !present[inst] && !a.tombstoned(inst) {
			hb.Used++
			hb.Instances = append(hb.Instances, a.pendingStatus(inst))
		}
	}
	// An upgrade between the old container's rename and the new one's
	// creation leaves nothing at the instance's name; it is still held.
	for _, inst := range a.journalList() {
		if haveMain[inst] || a.tombstoned(inst) {
			continue
		}
		if _, pend := a.readPending(inst); pend {
			continue
		}
		if us, ok := a.upgradeOnly(inst); ok {
			hb.Used++
			hb.Instances = append(hb.Instances, us)
		}
	}
	sort.Slice(hb.Instances, func(i, j int) bool { return hb.Instances[i].Instance < hb.Instances[j].Instance })

	free, err := a.memoryFreeMB(list)
	if err != nil {
		// Reporting nothing free is the safe error: placement avoids this
		// server until the reading works again.
		a.log.Warn("cannot read available memory", "err", err)
		free = 0
	}
	hb.MemoryFreeMB = free
	hf := a.d.Host()
	hb.MemTotalMB, hb.MemAvailableMB, hb.CPUCount, hb.Load1, hb.Load5 =
		hf.MemTotalMB, hf.MemAvailableMB, hf.CPUCount, hf.Load1, hf.Load5
	if err := hb.Validate(); err != nil {
		return zero, a.internalErr("tick", "", err)
	}
	return hb, nil
}

func (a *Agent) mu(f func()) {
	a.smu.Lock()
	defer a.smu.Unlock()
	f()
}

// restart starts an exited (or never-started) container itself, because
// Docker's on-failure policy does not (after a host reboot, or after its
// count is spent on exit codes it cannot tell apart). Waits double each
// attempt up to MaxRestartBackoff.
func (a *Agent) restart(ctx context.Context, inst string, st *runtime.State) {
	now := a.d.Now()
	if !a.backoffDue(inst, now) {
		return
	}

	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()
	if a.tombstoned(inst) || !a.stillDown(ctx, inst, st.ID) {
		return
	}
	err := a.d.Runtime.Start(ctx, st.ID)
	if err != nil {
		a.log.Warn("restart failed", "instance", inst, "err", err)
	} else {
		a.log.Info("restarted exited container", "instance", inst, "exit_code", st.ExitCode)
		st.Status, st.StartedAt = "running", now
	}

	a.bumpBackoff(inst, now)
}

// stillDown looks again right before a restart: the pass works from a list
// taken earlier, and an upgrade may have ended since. The container it listed
// can then be the one put aside as failed, and starting that one would run two
// on one token. The caller holds the instance lock.
func (a *Agent) stillDown(ctx context.Context, inst, id string) bool {
	if a.upgradeOpen(inst) {
		return false
	}
	st, ok, err := a.inspectNamed(ctx, inst, containerName(inst))
	return err == nil && ok && st.ID == id && !active(st)
}

func (a *Agent) backoffDue(inst string, now time.Time) bool {
	var due bool
	a.mu(func() {
		rs := a.restarts[inst]
		due = rs == nil || !now.Before(rs.next)
	})
	return due
}

func (a *Agent) bumpBackoff(inst string, now time.Time) {
	a.mu(func() {
		rs := a.restarts[inst]
		if rs == nil {
			rs = &restartState{}
			a.restarts[inst] = rs
		}
		rs.attempts++
		wait := a.cfg.RestartBackoff
		for i := 1; i < rs.attempts && wait < a.cfg.MaxRestartBackoff; i++ {
			wait *= 2
		}
		if wait > a.cfg.MaxRestartBackoff {
			wait = a.cfg.MaxRestartBackoff
		}
		rs.next = now.Add(wait)
	})
}

// sweepLeftovers deletes the data of instances that have a tombstone and no
// container, covering a teardown that removed the container and then failed
// or was interrupted before the data was gone.
func (a *Agent) sweepLeftovers(present map[string]bool) {
	entries, err := os.ReadDir(a.cfg.DataRoot + "/" + tombstoneDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(a.cfg.DataRoot, tombstoneDir, e.Name()))
		if err != nil {
			continue
		}
		var tomb tombstone
		inst := ""
		if json.Unmarshal(raw, &tomb) == nil {
			inst = tomb.Instance
		}
		if !instanceRE.MatchString(inst) || LocalName(inst) != e.Name() || present[inst] {
			continue
		}
		if _, err := os.Stat(a.dataDir(inst)); err != nil {
			continue
		}
		lk := a.lock(inst)
		lk.Lock()
		a.removeData(inst)
		lk.Unlock()
	}
}

// probeRunning refreshes the health cache for running containers, in
// parallel so one hung product does not stretch the pass by its timeout
// times the fleet, and forgets instances that are no longer running.
func (a *Agent) probeRunning(ctx context.Context, list []runtime.State, tombs []bool) {
	running := map[string]bool{}
	for i, st := range list {
		if st.Status == "running" && !tombs[i] {
			running[instanceOf(st)] = true
		}
	}
	a.mu(func() {
		for inst := range a.probes {
			if !running[inst] {
				delete(a.probes, inst)
			}
		}
	})
	if !a.cfg.HealthProbe {
		return
	}
	var wg sync.WaitGroup
	for inst := range running {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.probe(ctx, inst)
		}()
	}
	wg.Wait()
}
