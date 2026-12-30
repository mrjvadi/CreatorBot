package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// «تعویض ربات»: an upgrade that keeps the image and replaces PRODUCT_SETTINGS
// (the bot token). It runs through the same journal, health gate and crash
// recovery as an image change; these tests pin the part that is new: the old
// container, with its own environment, is what a failure returns to.

const (
	oldSettings = `{"bot_token":"111111111:OLD-token-OLD-token-OLD-token-OLD"}`
	newSettings = `{"bot_token":"222222222:NEW-token-NEW-token-NEW-token-NEW"}`
	badSettings = `{"bot_token":"333333333:BAD-token-BAD-token-BAD-token-BAD"}`
)

func (u *urig) settingsOf(name string) string {
	c, ok := u.rt.Container(name)
	if !ok {
		u.t.Fatalf("no container %s", name)
	}
	return envMap(c.Env)[productv1.EnvSettings]
}

func (u *urig) settingsReq(key, settings string) agentv1.UpgradeRequest {
	r := u.req(key, imgRef) // the image that already runs
	r.Version = "1.0.0"
	r.Settings = json.RawMessage(settings)
	return r
}

// seedSettings gives the running container known settings, as a provision with
// a bot token would have.
func (u *urig) seedSettings(settings string) {
	u.t.Helper()
	ok := u.rt.Mutate(LocalName(u.inst), func(st *runtime.State) {
		var env []string
		for _, kv := range st.Env {
			if !strings.HasPrefix(kv, productv1.EnvSettings+"=") {
				env = append(env, kv)
			}
		}
		st.Env = append(env, productv1.EnvSettings+"="+settings)
	})
	if !ok {
		u.t.Fatal("cannot seed settings")
	}
}

func ctxBG() context.Context { return context.Background() }

func TestSettingsSwapSucceeds(t *testing.T) {
	u := newUp(t)
	u.seedSettings(oldSettings)
	u.badSettings = "BAD-token"
	rep, err := u.a.Upgrade(ctxBG(), u.settingsReq("ts-1", newSettings))
	if err != nil {
		t.Fatal(err)
	}
	if rep.AlreadyCurrent || rep.Phase != agentv1.UpgradeStopping {
		t.Fatalf("a settings change on the running image must run, got %+v", rep)
	}
	j := u.finished()
	u.wantOutcome(j, agentv1.UpgradeSucceeded, "")
	u.noViolations()
	if got := u.settingsOf(LocalName(u.inst)); got != newSettings {
		t.Fatalf("the container runs with %q", got)
	}
	u.wantRunning(imgID)
	if u.has(prevName(u.inst)) || u.has(failedName(u.inst)) {
		t.Fatalf("leftovers: %+v", u.mine())
	}
	// The report outlives the work but the secret does not stay in the journal.
	if jj := u.journal(); strings.Contains(strings.Join(jj.Spec.Env, "\n"), "NEW-token") {
		t.Fatal("the finished journal still carries the settings")
	}
	// The same request again, under another key: the settings already run.
	before := len(u.rt.Calls())
	again, err := u.a.Upgrade(ctxBG(), u.settingsReq("ts-2", newSettings))
	if err != nil || !again.AlreadyCurrent {
		t.Fatalf("repeat = %+v, %v", again, err)
	}
	if len(u.rt.Calls()) != before {
		t.Fatal("a no-op settings change touched the engine")
	}
}

func TestSettingsSwapThatDoesNotComeUpPutsTheOldSettingsBack(t *testing.T) {
	u := newUp(t)
	u.seedSettings(oldSettings)
	u.badSettings = "BAD-token"
	if _, err := u.a.Upgrade(ctxBG(), u.settingsReq("ts-bad", badSettings)); err != nil {
		t.Fatal(err)
	}
	j := u.finished()
	u.wantOutcome(j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonUnhealthy)
	u.noViolations()
	u.wantRunning(imgID)
	if got := u.settingsOf(LocalName(u.inst)); got != oldSettings {
		t.Fatalf("after the rollback the container runs with %q, want the old settings", got)
	}
	if jj := u.journal(); strings.Contains(strings.Join(jj.Spec.Env, "\n"), "BAD-token") {
		t.Fatal("a rejected token stayed in the journal")
	}
}

func TestSettingsStayWhenNoneAreGiven(t *testing.T) {
	u := newUp(t)
	u.seedSettings(newSettings)
	u.mustUpgrade("up-9", newRef) // an ordinary image upgrade
	u.finished()
	if got := u.settingsOf(LocalName(u.inst)); got != newSettings {
		t.Fatalf("an image upgrade lost the settings: %q", got)
	}
}

// Every crash point of a settings change, both outcomes: always exactly one
// container, never two on one token, and the end state is the new settings
// when they are healthy and the old ones when they are not.
func TestSettingsSwapCrashSweep(t *testing.T) {
	for _, bad := range []bool{false, true} {
		total := 5
		if bad {
			total = 8
		}
		for _, mode := range []string{"before", "after"} {
			for n := 1; n <= total+1; n++ {
				t.Run(fmt.Sprintf("bad=%v/%s%d", bad, mode, n), func(t *testing.T) {
					u := newUp(t)
					u.seedSettings(oldSettings)
					u.badSettings = "BAD-token"
					target := newSettings
					if bad {
						target = badSettings
					}
					switch mode {
					case "before":
						u.rt.CrashBefore(n)
					default:
						u.rt.CrashAfter(n)
					}
					if _, err := u.a.Upgrade(ctxBG(), u.settingsReq("ts-1", target)); err != nil {
						t.Fatal(err)
					}
					u.a.Wait()
					if crashed := u.rt.Crashed(); crashed != (n <= total) {
						t.Fatalf("crashed = %v with a crash armed at call %d of %d", crashed, n, total)
					}
					u.restartAgent()
					j := u.converge()
					u.noViolations()
					u.wantRunning(imgID)
					want, outcome := newSettings, agentv1.UpgradeSucceeded
					if bad {
						want, outcome = oldSettings, agentv1.UpgradeRolledBack
					}
					if j.Outcome != outcome {
						t.Fatalf("outcome = %s (%s), want %s", j.Outcome, j.Reason, outcome)
					}
					if got := u.settingsOf(LocalName(u.inst)); got != want {
						t.Fatalf("the running container has %q, want %q", got, want)
					}
					if u.has(prevName(u.inst)) {
						t.Fatal("-prev left behind")
					}
				})
			}
		}
	}
}
