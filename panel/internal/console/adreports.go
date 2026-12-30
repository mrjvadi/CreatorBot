package console

import (
	"context"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
)

// AdReports is the ads service's reports by id. An empty user is an operator;
// the service decides what each asker may see.
type AdReports interface {
	Reports(ctx context.Context, req adsv1.ReportsRequest) (adsv1.ReportList, error)
	Report(ctx context.Context, user, id string) (adsv1.Report, error)
	ReportUsers(ctx context.Context, req adsv1.ReportUsersRequest) (adsv1.ReportUsers, error)
	ShareReport(ctx context.Context, user, id string, on bool, by string) (adsv1.Report, error)
	ReportLimits(ctx context.Context, user, id string) (adsv1.ReportLimits, error)
	SaveReportLimits(ctx context.Context, user, id string, l adsv1.ReportLimits, by string) (adsv1.ReportLimits, error)
	ReportSections(ctx context.Context) (adsv1.ReportSections, error)
	SaveReportSections(ctx context.Context, hidden []string, by string) (adsv1.ReportSections, error)
}

var _ AdReports = (*Client)(nil)

func (c *Client) Reports(ctx context.Context, req adsv1.ReportsRequest) (adsv1.ReportList, error) {
	req.Caller = c.ads()
	return ask[adsv1.ReportsRequest, adsv1.ReportList](ctx, c, adsv1.SubjReports, req)
}

func (c *Client) Report(ctx context.Context, user, id string) (adsv1.Report, error) {
	return ask[adsv1.ReportRequest, adsv1.Report](ctx, c, adsv1.SubjReport, adsv1.ReportRequest{Caller: c.ads(), User: user, ID: id})
}

func (c *Client) ReportUsers(ctx context.Context, req adsv1.ReportUsersRequest) (adsv1.ReportUsers, error) {
	req.Caller = c.ads()
	return ask[adsv1.ReportUsersRequest, adsv1.ReportUsers](ctx, c, adsv1.SubjReportUsers, req)
}

func (c *Client) ShareReport(ctx context.Context, user, id string, on bool, by string) (adsv1.Report, error) {
	return ask[adsv1.ReportShare, adsv1.Report](ctx, c, adsv1.SubjReportShare, adsv1.ReportShare{Caller: c.ads(), User: user, ID: id, On: on, By: by})
}

func (c *Client) ReportLimits(ctx context.Context, user, id string) (adsv1.ReportLimits, error) {
	return ask[adsv1.ReportRequest, adsv1.ReportLimits](ctx, c, adsv1.SubjReportLimits, adsv1.ReportRequest{Caller: c.ads(), User: user, ID: id})
}

func (c *Client) SaveReportLimits(ctx context.Context, user, id string, l adsv1.ReportLimits, by string) (adsv1.ReportLimits, error) {
	return ask[adsv1.SaveReportLimits, adsv1.ReportLimits](ctx, c, adsv1.SubjSaveReportLimits,
		adsv1.SaveReportLimits{Caller: c.ads(), User: user, ID: id, Limits: l, By: by})
}

func (c *Client) ReportSections(ctx context.Context) (adsv1.ReportSections, error) {
	return ask[adsv1.AdminRequest, adsv1.ReportSections](ctx, c, adsv1.SubjReportSections, adsv1.AdminRequest{Caller: c.ads()})
}

func (c *Client) SaveReportSections(ctx context.Context, hidden []string, by string) (adsv1.ReportSections, error) {
	return ask[adsv1.SaveReportSections, adsv1.ReportSections](ctx, c, adsv1.SubjSaveReportSections,
		adsv1.SaveReportSections{Caller: c.ads(), Hidden: hidden, By: by})
}
