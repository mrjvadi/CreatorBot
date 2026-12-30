package natsroles_test

import (
	"strings"
	"testing"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

func TestProductsOnlyAskForChatAndStatusAndOnlyThePanelAdministersAI(t *testing.T) {
	panelOnly := map[string]bool{}
	for _, s := range aiv1.PanelSubjects() {
		panelOnly[s] = true
	}
	products := map[string]bool{aiv1.SubjChat: true, aiv1.SubjStatus: true}
	for _, r := range allRoles(t) {
		for _, s := range r.Publish {
			if panelOnly[s] && r.Name != "panel" && !r.DevOnly {
				t.Errorf("%s may publish %q", r.Name, s)
			}
			if products[s] && r.Name != "product" && !r.DevOnly {
				t.Errorf("%s may publish %q", r.Name, s)
			}
		}
		for _, e := range r.Subscribe {
			if s := strings.Fields(e)[0]; (panelOnly[s] || products[s]) && r.Name != "aigate" {
				t.Errorf("%s may subscribe to %q", r.Name, s)
			}
		}
	}
}

func TestAigateAnswersInItsQueueAndMovesMoneyOnlyThroughHolds(t *testing.T) {
	g := byName(t, "aigate")
	sameSet(t, "aigate", subjectsOf(g), creatorv1.SubjInstance, walletv1.SubjBalance, walletv1.SubjHold,
		walletv1.SubjCapture, walletv1.SubjRelease)
	got := map[string]bool{}
	for _, e := range g.Subscribe {
		if f := strings.Fields(e); !strings.HasPrefix(f[0], "_INBOX.") {
			if len(f) != 2 || f[1] != aiv1.SubjQueue {
				t.Errorf("%q is not queue-qualified", e)
			}
			got[f[0]] = true
		}
	}
	for _, s := range aiv1.AllSubjects() {
		if !got[s] {
			t.Errorf("aigate does not answer %s", s)
		}
	}
}
