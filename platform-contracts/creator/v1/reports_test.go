package creatorv1

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReportsRequestAllowsOnlyThreeWindows(t *testing.T) {
	for _, d := range []int{7, 30, 90} {
		if err := (ReportsRequest{Caller: panelCaller, Days: d}).Validate(); err != nil {
			t.Errorf("days %d: %v", d, err)
		}
	}
	for _, d := range []int{-7, 0, 1, 8, 29, 31, 91, 365, 1 << 30} {
		if err := (ReportsRequest{Caller: panelCaller, Days: d}).Validate(); err == nil {
			t.Errorf("days %d was accepted", d)
		}
	}
	if err := (ReportsRequest{Days: 7}).Validate(); err == nil {
		t.Error("a request without a caller was accepted")
	}
}

func TestReportsSubjectIsAnOperatorSubject(t *testing.T) {
	if !strings.HasPrefix(SubjAdminReports, Service+".admin.") || strings.ContainsAny(SubjAdminReports, "*> ") {
		t.Fatalf("bad subject %q", SubjAdminReports)
	}
	for _, s := range []string{SubjAdminStats, SubjAdminInstances, SubjAdminPurchases, SubjAdminServers, SubjAdminTopups,
		SubjAdminTopupDecide, SubjAdminSlots, SubjAdminDeposits, SubjAdminPackagePlans, SubjAdminPackagePlanCreate, SubjAdminUserPackages} {
		if s == SubjAdminReports || strings.HasPrefix(s, SubjAdminReports+".") || strings.HasPrefix(SubjAdminReports, s+".") {
			t.Errorf("%q collides with %q", SubjAdminReports, s)
		}
	}
}

func TestReportsWireNames(t *testing.T) {
	b, _ := json.Marshal(Reports{Daily: []ReportDay{{Day: "2026-12-10"}}, ByProduct: []ReportProduct{{}}, ByPlan: []ReportPlan{{}}})
	for _, want := range []string{`"days"`, `"from"`, `"to"`, `"previous_from"`, `"revenue_asset"`, `"daily"`, `"day":"2026-12-10"`,
		`"purchases"`, `"renewals"`, `"paid_purchases"`, `"revenue_minor"`, `"other_asset_purchases"`, `"new_users"`, `"new_bots"`, `"ended"`,
		`"previous":{`, `"totals":{`, `"by_product"`, `"by_plan"`, `"running"`, `"active_bots_now"`, `"paying_customers"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("wire lacks %s: %s", want, b)
		}
	}
	// A report names nobody.
	for _, bad := range []string{"user_id", "token", "secret", "instance_id"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("wire mentions %q: %s", bad, b)
		}
	}
}
