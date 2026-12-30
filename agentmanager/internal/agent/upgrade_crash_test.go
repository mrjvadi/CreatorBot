package agent

import (
	"fmt"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// The crash table of UPGRADE.md §2.6. Each row kills the agent at one point
// of an upgrade (the fake engine fails every call from the nth on, as a dead
// process makes no more calls), starts a new agent on the same disk and the
// same engine, lets Tick recover, and checks the end state and, on every
// engine call along the way, that two containers of the instance never run
// at once and that -prev is not removed before the gate has passed.
//
// The nth mutating engine call of an upgrade:
//
//	healthy target: 1 stop(old) 2 rename(old→prev) 3 create(new) 4 start(new)
//	                5 remove(prev)
//	failing target: 1–4 as above, then 5 stop(new) 6 rename(new→failed)
//	                7 rename(prev→name) 8 start(old)
//
// "before n" is the process dying with the intent in the journal and call n
// not made; "after n" is call n made and not recorded.
type crashRow struct {
	row    string // the table's row
	mode   string // "before" or "after"
	n      int
	bad    bool
	expect agentv1.UpgradeOutcome
	reason string
}

func (u *urig) runCrash(mode string, n int, bad bool) upgradeJournal {
	u.t.Helper()
	target := newRef
	if bad {
		target = badRef
	}
	switch mode {
	case "before":
		u.rt.CrashBefore(n)
	case "after":
		u.rt.CrashAfter(n)
	}
	u.mustUpgrade("up-1", target)
	u.a.Wait()
	total := 5
	if bad {
		total = 8
	}
	if crashed := u.rt.Crashed(); crashed != (n <= total) {
		u.t.Fatalf("crashed = %v with a crash armed at call %d of %d", crashed, n, total)
	}
	if n <= total {
		// The journal says what the dead agent was about to do.
		want := agentv1.UpgradeStarting
		switch {
		case n == 1:
			want = agentv1.UpgradeStopping
		case n >= 5 && bad:
			want = agentv1.UpgradeRollingBack
		case n >= 5:
			want = agentv1.UpgradeCommitting
		}
		if got := u.journal().Phase; got != want {
			u.t.Fatalf("journal phase at the crash = %s, want %s", got, want)
		}
	}
	u.restartAgent()
	return u.converge()
}

func (u *urig) wantEnd(bad bool, j upgradeJournal) {
	u.t.Helper()
	if bad {
		u.wantOutcome(j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonUnhealthy)
		u.wantRunning(imgID)
		if u.has(prevName(u.inst)) {
			u.t.Error("-prev left after a rollback")
		}
		if f, ok := u.rt.Container(failedName(u.inst)); !ok || f.Status == "running" {
			u.t.Errorf("-failed = %+v (%v)", f, ok)
		}
	} else {
		u.wantOutcome(j, agentv1.UpgradeSucceeded, "")
		u.wantRunning(newID)
		if u.has(prevName(u.inst)) || u.has(failedName(u.inst)) {
			u.t.Errorf("leftovers after success: %+v", u.mine())
		}
	}
	u.noViolations()
}

func TestCrashTable(t *testing.T) {
	ok, rb := agentv1.UpgradeSucceeded, agentv1.UpgradeRolledBack
	rows := []crashRow{
		{"C1 journal stopping, nothing done", "before", 1, false, ok, ""},
		{"C1 …and the target fails", "before", 1, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C2 mid-stop of the old", "after", 1, false, ok, ""},
		{"C3 old stopped, journal not advanced", "before", 2, false, ok, ""},
		{"C3 …and the target fails", "after", 1, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C4 renamed to -prev, no new container", "after", 2, false, ok, ""},
		{"C4 …and the target fails", "after", 2, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C4 before the create", "before", 3, false, ok, ""},
		{"C5 created, not started", "after", 3, false, ok, ""},
		{"C5 …and the target fails", "after", 3, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C5 before the start", "before", 4, false, ok, ""},
		{"C6 started, journal still starting", "after", 4, false, ok, ""},
		{"C6 …and the target fails", "after", 4, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C8 committing, -prev still there", "before", 5, false, ok, ""},
		{"C8 -prev removed, journal not done", "after", 5, false, ok, ""},
		{"C9 rolling back, new still running", "before", 5, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C9 new stopped, not renamed", "after", 5, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C10 new set aside, old still -prev", "after", 6, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C10 before the old comes back", "before", 7, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C11 old has its name back, not started", "after", 7, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"C11 before the old starts", "before", 8, true, rb, agentv1.UpgradeReasonUnhealthy},
		{"old started, report not written", "after", 8, true, rb, agentv1.UpgradeReasonUnhealthy},
	}
	for _, row := range rows {
		t.Run(fmt.Sprintf("%s/%s%d", row.row, row.mode, row.n), func(t *testing.T) {
			u := newUp(t)
			j := u.runCrash(row.mode, row.n, row.bad)
			u.wantOutcome(j, row.expect, row.reason)
			u.wantEnd(row.bad, j)
		})
	}
}

// C6: the agent dies while the gate watches, and C7: right before the gate
// would have passed.
func TestCrashDuringTheGate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bad   bool
		at    int // the pause of the gate at which the engine goes away
		first agentv1.UpgradeOutcome
	}{
		{"C6 early in the window, healthy", false, 3, agentv1.UpgradeSucceeded},
		{"C7 one probe before the gate passes", false, 14, agentv1.UpgradeSucceeded},
		{"C6 in the window of a failing target", true, 40, agentv1.UpgradeRolledBack},
		{"C6 at the very end of the window", true, 119, agentv1.UpgradeRolledBack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newUp(t)
			target := newRef
			if tc.bad {
				target = badRef
			}
			n := 0
			u.onSleep = func() {
				if n++; n == tc.at {
					u.rt.SetUnavailable(true) // the agent can no longer reach the engine: it is gone
				}
			}
			u.mustUpgrade("up-1", target)
			u.a.Wait()
			if j := u.journal(); j.Phase != agentv1.UpgradeVerifying {
				t.Fatalf("phase at the crash = %s, want verifying", j.Phase)
			}
			u.onSleep = nil
			u.restartAgent()
			j := u.converge()
			u.wantEnd(tc.bad, j)
		})
	}
}

// C13: the host reboots in the middle of the window. Every container is down,
// Docker's on-failure policy does not start them, and the journal says
// verifying.
func TestCrashHostRebootDuringTheGate(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(fmt.Sprintf("bad=%v", bad), func(t *testing.T) {
			u := newUp(t)
			target := newRef
			if bad {
				target = badRef
			}
			n := 0
			u.onSleep = func() {
				if n++; n == 3 {
					for _, c := range u.rt.Containers() {
						u.rt.Exit(c.Name, 137)
					}
					u.rt.SetUnavailable(true)
				}
			}
			u.mustUpgrade("up-1", target)
			u.a.Wait()
			u.onSleep = nil
			u.clk.Add(10 * time.Minute) // the host was down a while: the window ran out
			u.restartAgent()
			j := u.converge()
			u.wantEnd(bad, j)
		})
	}
}

// A new container that was already stopped for a reason that will not change
// is not started again at recovery.
func TestRecoveryDoesNotRestartAConfigInvalidContainer(t *testing.T) {
	u := newUp(t)
	n := 0
	u.onSleep = func() {
		if n++; n == 2 {
			u.rt.Exit(LocalName(u.inst), 78)
			u.rt.SetUnavailable(true)
		}
	}
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	u.onSleep = nil
	u.restartAgent()
	j := u.converge()
	u.wantOutcome(j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonConfigInvalid)
	u.wantRunning(imgID)
	if got := u.rt.Count("start " + failedName(u.inst)); got != 0 {
		t.Errorf("the config-invalid container was started %d times", got)
	}
}

// The numbers in the table above are the real sequence of engine calls.
func TestUpgradeEngineCallCounts(t *testing.T) {
	for _, tc := range []struct {
		bad  bool
		want int
	}{{false, 5}, {true, 8}} {
		u := newUp(t)
		target := newRef
		if tc.bad {
			target = badRef
		}
		u.mustUpgrade("up-1", target)
		u.a.Wait()
		if got := u.rt.Ops(); got != tc.want {
			t.Errorf("bad=%v: %d mutating engine calls, want %d: %v", tc.bad, got, tc.want, u.calls())
		}
	}
}

// Every crash point of both paths, before and after each call, and one more
// run that does not crash at all: the end state is always the same and the
// invariants hold at every call.
func TestCrashSweep(t *testing.T) {
	for _, bad := range []bool{false, true} {
		total := 5
		if bad {
			total = 8
		}
		for _, mode := range []string{"before", "after"} {
			for n := 1; n <= total+1; n++ {
				t.Run(fmt.Sprintf("bad=%v/%s%d", bad, mode, n), func(t *testing.T) {
					u := newUp(t)
					u.wantEnd(bad, u.runCrash(mode, n, bad))
				})
			}
		}
	}
}

// Two crashes in a row: the recovery itself is interrupted, at every point.
func TestCrashDuringRecovery(t *testing.T) {
	for _, bad := range []bool{false, true} {
		total := 5
		if bad {
			total = 8
		}
		for first := 1; first <= 4; first++ {
			for second := 1; second <= total-first; second++ {
				t.Run(fmt.Sprintf("bad=%v/%d-then-%d", bad, first, second), func(t *testing.T) {
					u := newUp(t)
					target := newRef
					if bad {
						target = badRef
					}
					u.rt.CrashAfter(first)
					u.mustUpgrade("up-1", target)
					u.a.Wait()
					u.restartAgent()
					u.rt.CrashAfter(second) // the recovery dies too
					// The pass itself may meet the dead engine: that is the point.
					_, _ = u.a.Tick(t.Context())
					u.a.Wait()
					u.restartAgent()
					u.wantEnd(bad, u.converge())
				})
			}
		}
	}
}

// Closing the agent (SIGTERM of agentd) cancels the context mid-call. A
// cancelled call is neither a failed stop nor a failed create: it must leave
// the journal alone and be resumed, not turn into a rollback. (Found on a
// real engine, which reports the cancellation as the call's error.)
func TestCancelledCallIsResumedNotRolledBack(t *testing.T) {
	for _, tc := range []struct {
		op   string
		nth  int
		bad  bool
		want agentv1.UpgradeOutcome
	}{
		{"stop", 1, false, agentv1.UpgradeSucceeded},
		{"create", 1, false, agentv1.UpgradeSucceeded},
		{"start", 1, false, agentv1.UpgradeSucceeded},
		{"remove", 1, false, agentv1.UpgradeSucceeded},
		{"stop", 2, true, agentv1.UpgradeRolledBack},
		{"start", 2, true, agentv1.UpgradeRolledBack},
	} {
		t.Run(fmt.Sprintf("%s#%d/bad=%v", tc.op, tc.nth, tc.bad), func(t *testing.T) {
			u := newUp(t)
			n := 0
			cancel := func() {
				if n++; n == tc.nth {
					u.a.cancel()
				}
			}
			prevStart, prevRemove := u.rt.BeforeStart, u.rt.BeforeRemove
			switch tc.op {
			case "stop":
				u.rt.BeforeStop = func(string) { cancel() }
			case "create":
				u.rt.BeforeCreate = func(runtime.Spec) { cancel() }
			case "start":
				u.rt.BeforeStart = func(name string) { prevStart(name); cancel() }
			case "remove":
				u.rt.BeforeRemove = func(name string) { prevRemove(name); cancel() }
			}
			target := newRef
			if tc.bad {
				target = badRef
			}
			u.mustUpgrade("up-1", target)
			u.a.Wait()
			j := u.journal()
			if !j.open() {
				t.Fatalf("a cancelled %s ended the upgrade: %s/%s/%s", tc.op, j.Phase, j.Outcome, j.Reason)
			}
			if j.Phase == agentv1.UpgradeRollingBack && !tc.bad {
				t.Fatalf("a cancelled %s sent a healthy upgrade to rollback (%s)", tc.op, j.Reason)
			}
			u.restartAgent()
			end := u.converge()
			u.wantEnd(tc.bad, end)
		})
	}
}
