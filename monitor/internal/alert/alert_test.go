package alert_test

import (
	"slices"
	"testing"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/store"
)

var now = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

func world() alert.World {
	return alert.World{Now: now, Since: now.Add(-time.Hour), Restarts: map[string]int{},
		Servers: []monitorv1.Server{{Server: "s1", LastHeartbeat: now}}}
}

func bot(id, state string) monitorv1.Component {
	return monitorv1.Component{ID: "bot:" + id, Kind: alert.ComponentBot, Name: id, Server: "s1", State: state, Since: now.Add(-time.Hour)}
}

func keys(r alert.Result) []string {
	var out []string
	for _, c := range r.Conditions {
		if !c.Keep {
			out = append(out, c.Key)
		}
	}
	slices.Sort(out)
	return out
}

func expect(t *testing.T, w alert.World, want ...string) {
	t.Helper()
	if got := keys(alert.Evaluate(w)); !slices.Equal(got, want) {
		t.Fatalf("conditions %v, want %v", got, want)
	}
}

func TestASilentAgentSaysItOnceAndNothingAboutItsBots(t *testing.T) {
	w := world()
	w.Components = []monitorv1.Component{bot("a", "failed"), bot("b", "failed"),
		{ID: "svc:walletd", Kind: alert.ComponentService, Name: "walletd", Server: "s1", State: "exited", Since: now.Add(-time.Hour)}}
	w.Restarts["bot:a"] = 9
	w.Servers[0].LastHeartbeat = now.Add(-2 * time.Minute)
	w.Servers[0].Disk = monitorv1.Disk{TotalMB: 100_000, FreeMB: 10}
	expect(t, w, "agent:s1")
}

func TestAnAgentIsNotSilentForWhatWasMissedWhileTheMonitorWasDown(t *testing.T) {
	w := world()
	w.Since = now.Add(-10 * time.Second)
	w.Servers[0].LastHeartbeat = now.Add(-time.Hour)
	expect(t, w)
}

func TestAServiceSeenDownTwoWaysIsOneAlertAfterAMinute(t *testing.T) {
	w := world()
	w.Components = []monitorv1.Component{
		{ID: "svc:walletd", Kind: alert.ComponentService, Name: "walletd", Server: "s1", State: "exited", Since: now.Add(-2 * time.Minute)},
		{ID: "http:walletd", Kind: alert.ComponentProbe, Name: "walletd", State: "down", Since: now.Add(-2 * time.Minute)},
		{ID: "http:adsd", Kind: alert.ComponentProbe, Name: "adsd", State: "down", Since: now.Add(-10 * time.Second)},
	}
	expect(t, w, "service:walletd")
}

func TestBotsServersAndRestartsAreAlerted(t *testing.T) {
	w := world()
	w.Components = []monitorv1.Component{bot("a", "failed"), bot("b", "running"), bot("c", "stopped")}
	w.Restarts["bot:b"] = 3
	w.Restarts["bot:c"] = 2
	w.Servers[0].Disk = monitorv1.Disk{TotalMB: 100_000, FreeMB: 9_000}
	w.Servers[0].MemTotalMB, w.Servers[0].MemAvailableMB = 8000, 500
	expect(t, w, "disk:s1", "failed:bot:a", "memory:s1", "restart:bot:b")
}

func TestANewErrorAlertsAndAnOldOneThatRepeatsDoesNotStartANewMessage(t *testing.T) {
	w := world()
	w.Errors = []store.Activity{
		{ID: 1, OpenedAt: now.Add(-time.Minute), LastAt: now, Count: 1},
		{ID: 2, OpenedAt: now.Add(-48 * time.Hour), LastAt: now, Count: 900},
		{ID: 3, OpenedAt: now.Add(-time.Minute), LastAt: now, Resolved: true},
	}
	expect(t, w, "error:1")
}

func TestASpikeIsMuchMoreThanUsual(t *testing.T) {
	w := world()
	old := now.Add(-48 * time.Hour)
	w.Errors = []store.Activity{
		{ID: 1, OpenedAt: old, LastAt: now, Recent: 50, Before: 24}, // usual is 2 per period
		{ID: 2, OpenedAt: old, LastAt: now, Recent: 50, Before: 600},
		{ID: 3, OpenedAt: old, LastAt: now, Recent: 19},
	}
	expect(t, w, "spike:1")
}

func TestOneProblemIsOpenedOnceChangedAndClosed(t *testing.T) {
	off := func(string) bool { return false }
	w := world()
	w.Components = []monitorv1.Component{bot("a", "failed")}
	first := alert.Reconcile(nil, alert.Evaluate(w), off, nil)
	if len(first.Open) != 1 {
		t.Fatalf("%+v", first)
	}
	open := []store.Alert{{Key: first.Open[0].Key, Alert: monitorv1.Alert{ID: 1, Kind: first.Open[0].Kind, Args: first.Open[0].Args}}}
	if again := alert.Reconcile(open, alert.Evaluate(w), off, nil); len(again.Open)+len(again.Change)+len(again.Close) != 0 {
		t.Fatalf("%+v", again)
	}
	w.Servers[0].LastHeartbeat = now.Add(-time.Hour)
	w.Since = now.Add(-2 * time.Hour)
	silent := alert.Reconcile(open, alert.Evaluate(w), off, nil)
	if len(silent.Close) != 0 || len(silent.Open) != 1 {
		t.Fatalf("a bot's alert must be held while its agent is silent: %+v", silent)
	}
	w.Servers[0].LastHeartbeat, w.Components[0].State = now, "running"
	done := alert.Reconcile(open, alert.Evaluate(w), off, nil)
	if len(done.Close) != 1 || done.Close[0].Args["outcome"] != alert.OutcomeRecovered {
		t.Fatalf("%+v", done)
	}
}

func TestASwitchedOffKindIsNeitherOpenedNorClosed(t *testing.T) {
	w := world()
	w.Components = []monitorv1.Component{bot("a", "failed")}
	open := []store.Alert{{Key: "disk:s1", Alert: monitorv1.Alert{Kind: alert.KindDisk, Args: map[string]string{"server": "s1"}}}}
	got := alert.Reconcile(open, alert.Evaluate(w), func(string) bool { return true }, nil)
	if len(got.Open)+len(got.Change)+len(got.Close) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestCountsAreRounded(t *testing.T) {
	for in, want := range map[int64]int64{0: 0, 7: 7, 19: 10, 955: 900, 1000: 1000} {
		if got := alert.Rounded(in); got != want {
			t.Errorf("%d: %d want %d", in, got, want)
		}
	}
}
