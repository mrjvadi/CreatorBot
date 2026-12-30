package natsroles_test

import (
	"testing"

	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
)

func TestTheArchiveSubjectsReachOnlyTheRolesThatMayUseThem(t *testing.T) {
	b := startBus(t)
	m, _ := b.svc(t, "mediaarchive")
	catalog := answer(t, m, archivev1.SubjCatalog, archivev1.SubjQueue)
	admin := answer(t, m, archivev1.SubjAdminWithdraw, archivev1.SubjQueue)
	tg, _ := b.svc(t, "tgagent")
	call := answer(t, tg, tgagentv1.SubjCall, tgagentv1.SubjQueue)

	prod, pe := b.svc(t, "product")
	if res, err := ask(prod, archivev1.SubjCatalog); err != nil || res.Pong != 7 {
		t.Fatalf("product catalog: %+v %v", res, err)
	}
	if _, err := ask(prod, archivev1.SubjAdminWithdraw); err == nil || !pe.violation(archivev1.SubjAdminWithdraw) {
		t.Errorf("a product reached the withdraw subject: %v %v", err, pe.list)
	}
	panel, _ := b.svc(t, "panel")
	if res, err := ask(panel, archivev1.SubjAdminWithdraw); err != nil || res.Pong != 7 {
		t.Fatalf("panel withdraw: %+v %v", res, err)
	}
	if _, err := ask(m, tgagentv1.SubjCall); err != nil {
		t.Fatalf("mediaarchive cannot call tgagent: %v", err)
	}
	for _, role := range []string{"walletbot", "creatorbot", "adsbot", "ads", "edge", "memberbot"} {
		c, e := b.svc(t, role)
		if _, err := ask(c, archivev1.SubjCatalog); err == nil || !e.violation(archivev1.SubjCatalog) {
			t.Errorf("%s reached the catalog: %v %v", role, err, e.list)
		}
	}
	if catalog.Load() != 1 || admin.Load() != 1 || call.Load() != 1 {
		t.Fatalf("catalog=%d admin=%d call=%d", catalog.Load(), admin.Load(), call.Load())
	}
}
