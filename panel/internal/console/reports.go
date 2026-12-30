package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Reports is the operator's trend report (creator, svc.v1.creator.admin.reports).
// Read-only; days must be 7, 30 or 90 (creator refuses anything else).
type Reports interface {
	AdminReports(ctx context.Context, days int) (creatorv1.Reports, error)
}

func (c *Client) AdminReports(ctx context.Context, days int) (creatorv1.Reports, error) {
	return ask[creatorv1.ReportsRequest, creatorv1.Reports](ctx, c, creatorv1.SubjAdminReports, creatorv1.ReportsRequest{Caller: c.caller, Days: days})
}
