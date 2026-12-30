package api_test

import (
	"context"
	"strings"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/auth"
)

func TestTheAgentsBrokerReadsAndWritesOnlyItsOwnAudit(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c := creatorv1.Caller{ServiceID: "nilops", ServiceKey: auth.ComputeServiceKey("secret", "nilops")}
	bad := creatorv1.Caller{ServiceID: "nilops", ServiceKey: "nope"}
	audit := func(c creatorv1.Caller, action string) error {
		_, err := r.api.AdminPanelAuditAdd(ctx, creatorv1.PanelAuditAddRequest{Caller: c,
			Entry: creatorv1.PanelAuditEntry{Actor: "user:42", Action: action}})
		return err
	}
	reads := func(c creatorv1.Caller) []error {
		_, stats := r.api.AdminStats(ctx, creatorv1.AdminRequest{Caller: c})
		_, reports := r.api.AdminReports(ctx, creatorv1.ReportsRequest{Caller: c, Days: 7})
		_, bots := r.api.AdminInstances(ctx, creatorv1.Page{Caller: c, Limit: 5})
		return []error{stats, reports, bots, audit(c, "nil.bot.restart")}
	}
	for i, err := range reads(c) {
		if err != nil {
			t.Errorf("%d: refused: %v", i, err)
		}
	}
	for i, err := range reads(bad) {
		if err == nil {
			t.Errorf("%d: a wrong key was taken", i)
		}
	}
	_, users := r.api.AdminUsers(ctx, creatorv1.Page{Caller: c})
	_, credit := r.api.AdminUserCredit(ctx, creatorv1.AdminUserCreditRequest{AdminUserRequest: creatorv1.AdminUserRequest{Caller: c}})
	_, admins := r.api.AdminPanelAdminSet(ctx, creatorv1.PanelAdminSetRequest{Caller: c})
	_, log := r.api.AdminPanelAudit(ctx, creatorv1.PanelAuditRequest{Caller: c})
	for name, err := range map[string]error{"users": users, "credit": credit, "admins": admins, "audit log": log,
		"another's action": audit(c, "user.credit")} {
		if err == nil || !strings.Contains(err.Error(), "nilops") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
