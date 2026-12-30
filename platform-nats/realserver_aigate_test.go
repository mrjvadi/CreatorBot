package natsroles_test

import (
	"testing"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

func TestTheAISubjectsReachOnlyTheRolesThatMayUseThem(t *testing.T) {
	b := startBus(t)
	ai, _ := b.svc(t, "aigate")
	status := answer(t, ai, aiv1.SubjStatus, aiv1.SubjQueue)
	admin := answer(t, ai, aiv1.SubjAdminSettingsSave, aiv1.SubjQueue)
	creator, _ := b.svc(t, "creator")
	answer(t, creator, creatorv1.SubjInstance, creatorv1.SubjQueue)
	wallet, _ := b.svc(t, "wallet")
	answer(t, wallet, walletv1.SubjHold, walletv1.SubjQueue)

	prod, pe := b.svc(t, "product")
	if res, err := ask(prod, aiv1.SubjStatus); err != nil || res.Pong != 7 {
		t.Fatalf("product status: %+v %v", res, err)
	}
	if _, err := ask(prod, aiv1.SubjAdminSettingsSave); err == nil || !pe.violation(aiv1.SubjAdminSettingsSave) {
		t.Errorf("a product reached the settings: %v %v", err, pe.list)
	}
	panel, _ := b.svc(t, "panel")
	if res, err := ask(panel, aiv1.SubjAdminSettingsSave); err != nil || res.Pong != 7 {
		t.Fatalf("panel settings: %+v %v", res, err)
	}
	for _, s := range []string{creatorv1.SubjInstance, walletv1.SubjHold} {
		if _, err := ask(ai, s); err != nil {
			t.Fatalf("aigate cannot ask %s: %v", s, err)
		}
	}
	other, oe := b.svc(t, "aigate")
	if _, err := ask(other, walletv1.SubjTransfer); err == nil || !oe.violation(walletv1.SubjTransfer) {
		t.Errorf("aigate reached transfer: %v %v", err, oe.list)
	}
	if status.Load() != 1 || admin.Load() != 1 {
		t.Fatalf("status=%d admin=%d", status.Load(), admin.Load())
	}
}
