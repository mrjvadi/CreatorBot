package agent

import (
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
)

// A supervision pass lists the containers and acts later. When a rollback ends
// in between, what the list calls the instance's exited container is by then
// the failed one, put aside: starting it would run two on one token.
func TestAPassWithAnOldListDoesNotStartTheFailedContainer(t *testing.T) {
	u := newUp(t)
	u.mustUpgrade("up-1", badRef)
	u.wantOutcome(u.finished(), agentv1.UpgradeRolledBack, agentv1.UpgradeReasonUnhealthy)
	failed, ok := u.rt.Container(failedName(u.inst))
	if !ok {
		t.Fatal("the rollback kept no failed container")
	}
	listed := failed
	listed.Name, listed.Status = containerName(u.inst), "exited"

	u.a.restart(t.Context(), u.inst, &listed)

	u.noViolations()
	u.wantRunning(imgID)
}
