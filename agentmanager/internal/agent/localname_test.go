package agent

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

var dnsLabelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func TestAColonInstanceIdWorksEndToEnd(t *testing.T) {
	const id = "inst:pur_7a86d9352faaeeb5224c1690"
	r := newRig(t)
	rep := r.mustProvision(id, "k1")
	if rep.Instance != id {
		t.Fatalf("reply instance = %q", rep.Instance)
	}
	name := LocalName(id)
	st, ok := r.rt.Container(name)
	if !ok || st.Labels[LabelInstance] != id {
		t.Fatalf("container %q = %+v, %v", name, st, ok)
	}
	got := r.status(id)
	if got.Instance != id || got.Observed != agentv1.ObservedRunning || got.AdminURL != "http://"+name+":8081" {
		t.Fatalf("status = %+v", got)
	}
	if hb := r.tick(); len(hb.Instances) != 1 || hb.Instances[0].Instance != id || hb.Used != 1 {
		t.Fatalf("heartbeat = %+v", hb)
	}
	if _, err := os.Stat(r.root + "/" + name); err != nil {
		t.Fatalf("data dir: %v", err)
	}

	td, err := r.teardown(id, "t1")
	if err != nil || td.Instance != id {
		t.Fatalf("teardown = %+v, %v", td, err)
	}
	r.a.Wait()
	if _, ok := r.rt.Container(name); ok {
		t.Fatal("container survived teardown")
	}
	if _, err := os.Stat(r.tombstone(id)); err != nil {
		t.Fatalf("tombstone: %v", err)
	}
	if _, err := os.Stat(r.root + "/" + name); !os.IsNotExist(err) {
		t.Fatalf("data dir survived: %v", err)
	}
	if _, err := r.provision(id, "k2"); err == nil {
		t.Fatal("a torn-down colon instance came back")
	}
	if hb := r.tick(); len(hb.Instances) != 0 {
		t.Fatalf("heartbeat = %+v", hb)
	}
}

func TestATombstonedColonInstanceDataIsSweptByTick(t *testing.T) {
	const id = "inst:pur_x"
	r := newRig(t)
	if _, err := r.teardown(id, "t1"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, r.root+"/"+LocalName(id)+"/x", "left over")
	r.tick()
	if _, err := os.Stat(r.root + "/" + LocalName(id)); !os.IsNotExist(err) {
		t.Fatal("leftover data survived")
	}
}

func TestLocalNameIsAValidDNSLabelForTheLongestId(t *testing.T) {
	id := "a" + strings.Repeat(":", 127)
	if !instanceRE.MatchString(id) {
		t.Fatal("128-char id should be accepted")
	}
	n := LocalName(id)
	if len(n) > 63 || !dnsLabelRE.MatchString(n) || n != strings.ToLower(n) {
		t.Fatalf("name %q is not a DNS label", n)
	}
	if LocalName(id) != n {
		t.Fatal("not deterministic")
	}
}

func TestIdsThatCollideUnderNaiveReplacementGetDifferentNames(t *testing.T) {
	if LocalName("inst:a") == LocalName("inst-a") {
		t.Fatal("inst:a and inst-a share a name")
	}
}

func TestAContainerWhoseLabelDiffersIsNeverActedOn(t *testing.T) {
	r := newRig(t)
	r.rt.AddContainer(runtime.State{Name: LocalName("inst:a"), Status: "running",
		Labels: map[string]string{LabelManaged: "true", LabelInstance: "inst:other", LabelProvisionKey: "k1"}})

	_, err := r.provision("inst:a", "k1")
	wantErr(t, err, errorsv1.CodeAlreadyExists, ReasonOtherKey)
	if st := r.status("inst:a"); st.Observed != agentv1.ObservedUnknown {
		t.Fatalf("status = %+v", st)
	}
	if _, err := r.teardown("inst:a", "t1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.rt.Container(LocalName("inst:a")); !ok {
		t.Fatal("foreign container was removed")
	}
	if got := r.rt.Calls(); len(got) != 0 {
		t.Fatalf("engine mutated: %v", got)
	}
}

func TestUnsafeInstanceIdsAreStillRefused(t *testing.T) {
	r := newRig(t)
	for _, id := range []string{"..", "a/b", "a.b", "../etc", "a b", ":a", "a\x00", "", strings.Repeat("a", 129)} {
		_, err := r.provision(id, "k1")
		if err == nil {
			t.Errorf("provision(%q) accepted", id)
			continue
		}
		var e *errorsv1.Error
		if !errors.As(err, &e) || e.Code != errorsv1.CodeInvalidArgument {
			t.Errorf("provision(%q) = %v", id, err)
		}
	}
}
