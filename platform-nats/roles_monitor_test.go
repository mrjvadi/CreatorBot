package natsroles_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	natsroles "github.com/mrjvadi/platform-nats"
)

func TestTheMonitorMayOnlyReadAnotherService(t *testing.T) {
	m := byName(t, "monitor")
	if !slices.Equal(m.Publish, []string{
		monitorv1.ObserveSubject("*"), creatorv1.SubjInstances, creatorv1.SubjInstance,
		creatorv1.SubjInstanceFind, creatorv1.SubjInstanceCheck, creatorv1.SubjInstanceRestart,
		creatorv1.SubjInstanceNames, creatorv1.SubjEdgeHealth, pbotv1.SubjToken(pbotv1.Monitor),
	}) {
		t.Fatalf("monitor publishes %v", m.Publish)
	}
	for _, s := range append(append([]string{}, m.Publish...), m.Subscribe...) {
		if strings.Contains(s, "wallet") || strings.HasPrefix(s, "pay.") {
			t.Errorf("monitor holds a money subject %q", s)
		}
	}
}

func TestOnlyTheMonitorObservesAndOnlyThePanelAsksTheMonitor(t *testing.T) {
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue
		}
		pub := subjectsOf(r)
		if pub[monitorv1.ObserveSubject("*")] != (r.Name == "monitor") {
			t.Errorf("%s publishing observe = %v", r.Name, pub[monitorv1.ObserveSubject("*")])
		}
		for _, s := range monitorv1.AllSubjects() {
			// The e2e role is dev only and skipped above.
			// The operations broker reads the live state and the errors only.
			reads := r.Name == "nilops" && (s == monitorv1.SubjOverview || s == monitorv1.SubjErrors)
			if pub[s] != (r.Name == "panel" || reads) {
				t.Errorf("%s publishing %s = %v", r.Name, s, pub[s])
			}
		}
	}
}

func TestOnARealServerTheMonitorCannotCommandAnAgent(t *testing.T) {
	b := startBus(t)
	agent, _ := b.svc(t, natsroles.AgentRoleName("s1"))
	observed := answer(t, agent, monitorv1.ObserveSubject("s1"), monitorv1.ObserveQueue)
	torn := answer(t, agent, agentv1.Subject("s1", agentv1.CmdTeardown), agentv1.SubjQueue)

	mon, _ := b.svc(t, "monitor")
	ctx := context.Background()
	if _, err := natsx.Request[pingReq, pingRes](ctx, mon, monitorv1.ObserveSubject("s1"), pingReq{}); err != nil {
		t.Fatalf("observe refused: %v", err)
	}
	if _, err := natsx.Request[pingReq, pingRes](ctx, mon, agentv1.Subject("s1", agentv1.CmdTeardown), pingReq{}); err == nil {
		t.Fatal("the monitor's teardown was answered")
	}
	if observed.Load() != 1 || torn.Load() != 0 {
		t.Fatalf("observed %d, torn %d", observed.Load(), torn.Load())
	}
}

// LAW-MONITOR-02: the login subject is the panel's alone to publish and
// monitord's alone to answer; nobody else may forge or read sign-in events.
func TestOnlyThePanelReportsLoginsAndOnlyTheMonitorAnswers(t *testing.T) {
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue
		}
		if got := subjectsOf(r)[monitorv1.SubjLogin]; got != (r.Name == "panel") {
			t.Errorf("%s publishing login events = %v", r.Name, got)
		}
		sub := false
		for _, s := range r.Subscribe {
			if s == monitorv1.SubjLogin || strings.HasPrefix(s, monitorv1.SubjLogin+" ") {
				sub = true
			}
		}
		if sub != (r.Name == "monitor") {
			t.Errorf("%s subscribing to login events = %v", r.Name, sub)
		}
	}
}
