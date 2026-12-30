package api_test

import (
	"context"
	"strings"
	"testing"

	creator "github.com/mrjvadi/platform-contracts/creator/v1"
)

func TestAdminReportsIsOperatorOnlyAndTakesOnlyThreeWindows(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.api.AdminReports(ctx, creator.ReportsRequest{Caller: r.ads, Days: 7}); err == nil || !strings.Contains(err.Error(), "not an operator") {
		t.Fatalf("a non-operator got %v", err)
	}
	for _, days := range []int{0, 1, 8, 365, -7} {
		if _, err := r.api.AdminReports(ctx, creator.ReportsRequest{Caller: r.hub, Days: days}); err == nil || !strings.Contains(err.Error(), "days must be") {
			t.Errorf("days %d: %v", days, err)
		}
	}
	for _, days := range []int{7, 30, 90} {
		got, err := r.api.AdminReports(ctx, creator.ReportsRequest{Caller: r.hub, Days: days})
		if err != nil || got.Days != days || len(got.Daily) != days {
			t.Fatalf("days %d: %v %+v", days, err, got.Totals)
		}
	}
}
