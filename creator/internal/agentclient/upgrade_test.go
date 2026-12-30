package agentclient_test

import (
	"context"
	"sync"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/agentclient"
)

type upgradeStub struct {
	mu       sync.Mutex
	upgrades []agentv1.UpgradeRequest
	jobs     []agentv1.JobRequest
	known    map[string]agentv1.InstanceStatus
	refuse   string // a reason to refuse upgrades with
}

func (a *upgradeStub) serve(t *testing.T, conn *natsx.Conn, server string) {
	t.Helper()
	if err := conn.QueueRespond(agentv1.Subject(server, agentv1.CmdUpgrade), agentv1.SubjQueue,
		func(_ context.Context, body []byte) (any, error) {
			r, err := natsx.Decode[agentv1.UpgradeRequest](body)
			if err != nil {
				return errorsv1.Fail[agentv1.UpgradeReply](errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())), nil
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			a.upgrades = append(a.upgrades, r)
			if a.refuse != "" {
				return errorsv1.Fail[agentv1.UpgradeReply](errorsv1.New(errorsv1.CodeFailedPrecondition, "no").WithReason(a.refuse)), nil
			}
			return errorsv1.Ok(agentv1.UpgradeReply{Instance: r.Instance, Phase: agentv1.UpgradeStopping}), nil
		}); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueueRespond(agentv1.Subject(server, agentv1.CmdJob), agentv1.SubjQueue,
		func(_ context.Context, body []byte) (any, error) {
			r, _ := natsx.Decode[agentv1.JobRequest](body)
			a.mu.Lock()
			defer a.mu.Unlock()
			a.jobs = append(a.jobs, r)
			return errorsv1.Ok(agentv1.JobReply{Key: r.Key, State: agentv1.JobRunning}), nil
		}); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueueRespond(agentv1.Subject(server, agentv1.CmdStatus), agentv1.SubjQueue,
		func(_ context.Context, body []byte) (any, error) {
			r, _ := natsx.Decode[agentv1.StatusRequest](body)
			a.mu.Lock()
			defer a.mu.Unlock()
			st, ok := a.known[r.Instance]
			if !ok {
				return errorsv1.Fail[agentv1.StatusReply](errorsv1.New(errorsv1.CodeNotFound, "no such instance")), nil
			}
			return errorsv1.Ok(st), nil
		}); err != nil {
		t.Fatal(err)
	}
}

func upgradeSetup(t *testing.T) (*agentclient.Client, *upgradeStub) {
	t.Helper()
	url := broker(t)
	a := &upgradeStub{known: map[string]agentv1.InstanceStatus{}}
	a.serve(t, dial(t, url), "srv-1")
	c, err := agentclient.New(dial(t, url), "creator", "key")
	if err != nil {
		t.Fatal(err)
	}
	return c, a
}

const pinned = "registry/uploader@sha256:abc"

func TestUpgradeAddressesTheServerWithTheItemKey(t *testing.T) {
	c, a := upgradeSetup(t)
	ctx := context.Background()
	if err := c.Upgrade(ctx, "srv-1", "up:ro_1:000001", "inst:1", pinned, "1.1.0", 512); err != nil {
		t.Fatal(err)
	}
	if len(a.upgrades) != 1 {
		t.Fatalf("upgrades = %+v", a.upgrades)
	}
	got := a.upgrades[0]
	if got.Key != "up:ro_1:000001" || got.Instance != "inst:1" || got.ArtifactRef != pinned || got.Version != "1.1.0" || got.MemoryMB != 512 || got.Caller.ServiceID != "creator" {
		t.Fatalf("wire = %+v", got)
	}
	// Sending it again is the same command; the client adds nothing of its own.
	if err := c.Upgrade(ctx, "srv-1", "up:ro_1:000001", "inst:1", pinned, "1.1.0", 512); err != nil {
		t.Fatal(err)
	}
	if len(a.upgrades) != 2 || a.upgrades[1].Key != got.Key {
		t.Fatalf("upgrades = %+v", a.upgrades)
	}
}

func TestAnUpgradeRefusalKeepsItsReasonAndMalformedOnesNeverLeave(t *testing.T) {
	c, a := upgradeSetup(t)
	ctx := context.Background()
	a.refuse = agentv1.ReasonImageNotAllowed
	err := c.Upgrade(ctx, "srv-1", "k", "inst:1", pinned, "1.1.0", 0)
	if err == nil || errorsv1.Reason(err) != agentv1.ReasonImageNotAllowed || errorsv1.CodeOf(err) != errorsv1.CodeFailedPrecondition {
		t.Fatalf("refusal = %v (%s/%s)", err, errorsv1.CodeOf(err), errorsv1.Reason(err))
	}
	n := len(a.upgrades)
	for name, fn := range map[string]func() error{
		"unpinned":  func() error { return c.Upgrade(ctx, "srv-1", "k", "inst:1", "registry/up:latest", "1", 0) },
		"no key":    func() error { return c.Upgrade(ctx, "srv-1", "", "inst:1", pinned, "1", 0) },
		"no server": func() error { return c.Upgrade(ctx, "", "k", "inst:1", pinned, "1", 0) },
		"silent":    func() error { return c.Upgrade(ctx, "srv-9", "k", "inst:1", pinned, "1", 0) },
	} {
		if fn() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if len(a.upgrades) != n {
		t.Fatalf("a malformed upgrade reached the agent")
	}
	if err := c.Upgrade(ctx, "srv-9", "k", "inst:1", pinned, "1", 0); errorsv1.CodeOf(err) != errorsv1.CodeUnavailable {
		t.Fatalf("a silent server must be unavailable (a transport failure, not a verdict): %v", err)
	}
}

func TestJobCarriesTheMigrateKindAndTheKey(t *testing.T) {
	c, a := upgradeSetup(t)
	if err := c.Job(context.Background(), "srv-1", "mig:ver_2:srv-1:1", "uploader", "1.1.0", pinned); err != nil {
		t.Fatal(err)
	}
	if len(a.jobs) != 1 {
		t.Fatalf("jobs = %+v", a.jobs)
	}
	j := a.jobs[0]
	if j.Kind != agentv1.JobMigrate || j.Key != "mig:ver_2:srv-1:1" || j.Product != "uploader" || j.Version != "1.1.0" || j.ArtifactRef != pinned {
		t.Fatalf("wire = %+v", j)
	}
	if err := c.Job(context.Background(), "srv-1", "k", "uploader", "1.1.0", "registry/up:latest"); err == nil {
		t.Fatal("an unpinned job left")
	}
}

func TestUpgradeStatusReadsTheAgentsWordAboutTheUpgrade(t *testing.T) {
	c, a := upgradeSetup(t)
	ctx := context.Background()
	a.known["inst:1"] = agentv1.InstanceStatus{Instance: "inst:1", Observed: agentv1.ObservedProvisioning,
		Upgrade: &agentv1.UpgradeStatus{Key: "up:x", Target: pinned, Phase: agentv1.UpgradeVerifying}}
	a.known["inst:2"] = agentv1.InstanceStatus{Instance: "inst:2", Observed: agentv1.ObservedRunning}
	st, err := c.UpgradeStatus(ctx, "srv-1", "inst:1")
	if err != nil || st == nil || st.Key != "up:x" || st.Phase != agentv1.UpgradeVerifying {
		t.Fatalf("%+v %v", st, err)
	}
	if st, err := c.UpgradeStatus(ctx, "srv-1", "inst:2"); err != nil || st != nil {
		t.Fatalf("an instance never upgraded: %+v %v", st, err)
	}
	if st, err := c.UpgradeStatus(ctx, "srv-1", "inst:nobody"); err != nil || st != nil {
		t.Fatalf("an unknown instance: %+v %v", st, err)
	}
	if _, err := c.UpgradeStatus(ctx, "srv-9", "inst:1"); err == nil {
		t.Fatal("a silent server is not 'no upgrade'")
	}
}
