package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

func (r *rig) restartInstance(instance, key string) error {
	_, err := r.a.Restart(context.Background(), agentv1.RestartRequest{Caller: creator(), Key: key, Instance: instance})
	r.a.Wait()
	return err
}

func TestRestartStopsAndStartsTheSameContainer(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	before, _ := r.rt.Container(LocalName("a"))
	seen := len(r.rt.Calls())
	if err := r.restartInstance("a", "r1"); err != nil {
		t.Fatal(err)
	}
	var verbs []string
	for _, c := range r.rt.Calls()[seen:] {
		verb, _, _ := strings.Cut(c, " ")
		verbs = append(verbs, verb)
	}
	if !reflect.DeepEqual(verbs, []string{"stop", "start"}) {
		t.Fatalf("restart did %v", r.rt.Calls()[seen:])
	}
	after, _ := r.rt.Container(LocalName("a"))
	if after.ID != before.ID || after.Image != before.Image || !reflect.DeepEqual(after.Env, before.Env) || after.Status != "running" {
		t.Fatalf("container changed: %+v then %+v", before, after)
	}
}

func TestRestartRefusesWhatItMustNotTouch(t *testing.T) {
	r := newRig(t)
	wantErr(t, r.restartInstance("nobody", "r1"), errorsv1.CodeFailedPrecondition, ReasonNotFound)
	r.mustProvision("a", "k1")
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	wantErr(t, r.restartInstance("a", "r2"), errorsv1.CodeFailedPrecondition, ReasonInstanceGone)
	_, err := r.a.Restart(context.Background(), agentv1.RestartRequest{Key: "r3", Instance: "a",
		Caller: agentv1.Caller{ServiceID: "creator", ServiceKey: "wrong"}})
	if err == nil {
		t.Fatal("an unproven caller restarted a bot")
	}
}

func TestATeardownDuringARestartWins(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.BeforeStop = func(string) {
		r.rt.BeforeStop = nil
		if _, err := r.teardown("a", "t1"); err != nil {
			t.Error(err)
		}
	}
	seen := len(r.rt.Calls())
	if err := r.restartInstance("a", "r1"); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.rt.Calls()[seen:] {
		if strings.HasPrefix(c, "start ") {
			t.Fatalf("started a torn-down bot: %v", r.rt.Calls()[seen:])
		}
	}
}

// The platform stops a bot in one way only: teardown (a lapsed subscription,
// a removal). There is no pause command, and the tombstone it writes is what
// the agent reads, also while the container is still up.
func TestABotStoppedJustBeforeIsNotRestarted(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	release := make(chan struct{})
	r.rt.BeforeStop = func(string) { <-release }
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	// The teardown is accepted and its container has not stopped yet.
	_, err := r.a.Restart(context.Background(), agentv1.RestartRequest{Caller: creator(), Key: "r1", Instance: "a"})
	close(release)
	r.a.Wait()
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonInstanceGone)
}
