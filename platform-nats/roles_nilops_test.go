package natsroles_test

import (
	"context"
	"slices"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

func TestTheAgentMayOnlyAskTheBroker(t *testing.T) {
	a := byName(t, "nilagent")
	if !slices.Equal(a.Publish, append(nilopsv1.AllSubjects(), pbotv1.SubjToken(pbotv1.Nil))) || !slices.Equal(a.Subscribe, []string{"_INBOX.nilagent.>"}) || a.AllowResponses {
		t.Fatalf("nilagent = %+v", a)
	}
	for _, r := range allRoles(t) {
		for _, s := range nilopsv1.AllSubjects() {
			if subjectsOf(r)[s] && r.Name != "nilagent" && !r.DevOnly {
				t.Errorf("%s may publish %s", r.Name, s)
			}
		}
	}
}

func TestOnARealServerTheAgentCannotReachThePlatform(t *testing.T) {
	b := startBus(t)
	broker, _ := b.svc(t, "nilops")
	asked := answer(t, broker, nilopsv1.SubjRun, nilopsv1.Queue)
	creator, _ := b.svc(t, "creator")
	restarted := answer(t, creator, creatorv1.SubjInstanceRestart, creatorv1.SubjQueue)

	agent, _ := b.svc(t, "nilagent")
	ctx := context.Background()
	if _, err := natsx.Request[pingReq, pingRes](ctx, agent, nilopsv1.SubjRun, pingReq{}); err != nil || asked.Load() != 1 {
		t.Fatalf("the broker was not reached: %v", err)
	}
	if _, err := natsx.Request[pingReq, pingRes](ctx, agent, creatorv1.SubjInstanceRestart, pingReq{}); err == nil || restarted.Load() != 0 {
		t.Fatalf("the agent reached creator: %v", err)
	}
}

func TestTheBrokerHoldsExactlyWhatItsCatalogueNeeds(t *testing.T) {
	b := byName(t, "nilops")
	want := []string{
		creatorv1.SubjAdminReports, creatorv1.SubjAdminStats, creatorv1.SubjAdminUser, creatorv1.SubjAdminInstances,
		creatorv1.SubjInstanceFind, creatorv1.SubjInstanceRestart, creatorv1.SubjAdminPanelAuditAdd,
		monitorv1.SubjOverview, monitorv1.SubjErrors,
	}
	if !slices.Equal(b.Publish, want) {
		t.Fatalf("nilops publishes %v", b.Publish)
	}
}
