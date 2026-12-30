package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

func TestTheTombstoneIsWrittenBeforeTheContainerIsStopped(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	var atStop, atRemove bool
	r.rt.BeforeStop = func(string) { _, err := os.Stat(r.tombstone("a")); atStop = err == nil }
	r.rt.BeforeRemove = func(string) { _, err := os.Stat(r.tombstone("a")); atRemove = err == nil }
	rep, err := r.teardown("a", "t1")
	if err != nil || rep.Observed != agentv1.ObservedStopped {
		t.Fatalf("rep = %+v, %v; want stopped while removal runs", rep, err)
	}
	r.a.Wait()
	if !atStop || !atRemove {
		t.Fatalf("tombstone present at stop=%v remove=%v", atStop, atRemove)
	}
}

func TestTeardownStopsRemovesAndDeletesTheData(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	writeFile(t, filepath.Join(r.root, LocalName("a"), "state.db"), "data")
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	calls := strings.Join(r.rt.Calls(), ",")
	if !strings.Contains(calls, "stop "+LocalName("a")+",remove "+LocalName("a")) {
		t.Fatalf("calls = %s", calls)
	}
	if _, ok := r.rt.Container(LocalName("a")); ok {
		t.Fatal("container still there")
	}
	if _, err := os.Stat(filepath.Join(r.root, LocalName("a"))); !os.IsNotExist(err) {
		t.Fatalf("data dir survived: %v", err)
	}
	rep, _ := r.teardown("a", "t1")
	if rep.Observed != agentv1.ObservedGone {
		t.Fatalf("after removal teardown says %s", rep.Observed)
	}
}

func TestTheTombstoneHoldsTheKeyAndTheTimeAndNoTempFileRemains(t *testing.T) {
	r := newRig(t)
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(r.tombstone("a"))
	if err != nil || !strings.Contains(string(body), `"key":"t1"`) || !strings.Contains(string(body), "2026-10-30") {
		t.Fatalf("tombstone = %q, %v", body, err)
	}
	entries, _ := os.ReadDir(filepath.Join(r.root, ".tombstones"))
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
}

func TestARepeatedTeardownGivesTheSameAnswerAndNoError(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	block := make(chan struct{})
	r.rt.BeforeStop = func(string) { <-block }
	first, err1 := r.teardown("a", "t1")
	second, err2 := r.teardown("a", "t1")
	close(block)
	r.a.Wait()
	third, err3 := r.teardown("a", "t1")
	if err1 != nil || err2 != nil || err3 != nil {
		t.Fatalf("errors: %v %v %v", err1, err2, err3)
	}
	if first.Observed != agentv1.ObservedStopped || second.Observed != agentv1.ObservedStopped || third.Observed != agentv1.ObservedGone {
		t.Fatalf("answers: %s %s %s", first.Observed, second.Observed, third.Observed)
	}
	if n := r.rt.Count("remove " + LocalName("a")); n != 1 {
		t.Fatalf("removed %d times", n)
	}
}

func TestTheFirstTombstoneKeyIsKept(t *testing.T) {
	r := newRig(t)
	r.teardown("a", "first")
	r.teardown("a", "second")
	body, _ := os.ReadFile(r.tombstone("a"))
	if !strings.Contains(string(body), "first") || strings.Contains(string(body), "second") {
		t.Fatalf("tombstone = %s", body)
	}
}

func TestTeardownOfAnInstanceNeverSeenWritesTheTombstoneAndSaysGone(t *testing.T) {
	r := newRig(t)
	rep, err := r.teardown("ghost", "t1")
	if err != nil || rep.Observed != agentv1.ObservedGone {
		t.Fatalf("rep = %+v, %v", rep, err)
	}
	if _, err := os.Stat(r.tombstone("ghost")); err != nil {
		t.Fatalf("no tombstone: %v", err)
	}
	if len(r.rt.Calls()) != 0 {
		t.Fatalf("engine mutated: %v", r.rt.Calls())
	}
}

func TestTeardownRefusesToTouchAContainerThatIsNotManaged(t *testing.T) {
	r := newRig(t)
	r.rt.AddContainer(runtime.State{Name: LocalName("a"), Status: "running", Labels: map[string]string{"platform.managed": "false"}})
	rep, err := r.teardown("a", "t1")
	if err != nil || rep.Observed != agentv1.ObservedGone {
		t.Fatalf("rep = %+v, %v", rep, err)
	}
	r.a.Wait()
	r.tick()
	if got := r.rt.Calls(); len(got) != 0 {
		t.Fatalf("an unmanaged container was touched: %v", got)
	}
	if _, ok := r.rt.Container(LocalName("a")); !ok {
		t.Fatal("unmanaged container was removed")
	}
}

func TestTeardownWithAnEngineDownKeepsTheTombstoneAndReportsUnavailable(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.SetUnavailable(true)
	_, err := r.teardown("a", "t1")
	wantErr(t, err, errorsv1.CodeUnavailable, "")
	if _, err := os.Stat(r.tombstone("a")); err != nil {
		t.Fatalf("tombstone lost: %v", err)
	}
}

func TestAFailedRemoveIsRetriedByTheNextTick(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.RemoveErr = errors.New("device busy")
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if _, ok := r.rt.Container(LocalName("a")); !ok {
		t.Fatal("remove should have failed")
	}
	r.tick()
	if _, ok := r.rt.Container(LocalName("a")); ok {
		t.Fatal("Tick did not finish the teardown")
	}
	if _, err := os.Stat(filepath.Join(r.root, LocalName("a"))); !os.IsNotExist(err) {
		t.Fatal("data survived")
	}
}

func TestTickFinishesATeardownWhoseTombstoneExistsButTheContainerRemains(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	// As if the agent died right after writing the tombstone.
	writeFile(t, r.tombstone("a"), `{"key":"t1"}`)
	hb := r.tick()
	if _, ok := r.rt.Container(LocalName("a")); ok {
		t.Fatal("container survived Tick")
	}
	if hb.Used != 0 {
		t.Fatalf("Used = %d, a tombstoned instance must not count", hb.Used)
	}
	if st := r.status("a"); st.Observed != agentv1.ObservedGone {
		t.Fatalf("status = %s", st.Observed)
	}
}

func TestTickSweepsDataLeftBehindAfterTheContainerIsGone(t *testing.T) {
	r := newRig(t)
	writeFile(t, r.tombstone("a"), `{"instance":"a"}`)
	writeFile(t, filepath.Join(r.root, LocalName("a"), "x"), "left over")
	r.tick()
	if _, err := os.Stat(filepath.Join(r.root, LocalName("a"))); !os.IsNotExist(err) {
		t.Fatal("leftover data survived")
	}
}

func TestATeardownCompletionIsNotStartedTwiceForOneInstance(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	block := make(chan struct{})
	r.rt.BeforeStop = func(string) { <-block }
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := r.a.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	close(block)
	r.a.Wait()
	if n := r.rt.Count("stop " + LocalName("a")); n != 1 {
		t.Fatalf("stopped %d times", n)
	}
}

func TestStatusAfterTeardownIsStoppedWhileTheContainerRemainsThenGone(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	block := make(chan struct{})
	r.rt.BeforeStop = func(string) { <-block }
	r.teardown("a", "t1")
	if st := r.status("a"); st.Observed != agentv1.ObservedStopped || st.AdminURL != "" {
		t.Fatalf("status = %+v", st)
	}
	close(block)
	r.a.Wait()
	if st := r.status("a"); st.Observed != agentv1.ObservedGone {
		t.Fatalf("status = %+v", st)
	}
}

func TestCloseCancelsBackgroundWorkAndNewWorkIsNotAccepted(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.a.Close()
	if r.a.bg(func(context.Context) {}) {
		t.Fatal("bg accepted work after Close")
	}
	_ = time.Second
}
