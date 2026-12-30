package botui

import (
	"context"
	"fmt"
	"strings"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Ads is everything the bot asks of the platform: the five advertiser
// subjects and the wallet balance. Nothing else, and no database. The caller
// identity is the implementation's, never the request's.
type Ads interface {
	MyCampaigns(ctx context.Context, user string) ([]adsv1.Campaign, error)
	Create(ctx context.Context, req adsv1.CreateCampaign) (adsv1.Campaign, error)
	Fund(ctx context.Context, req adsv1.FundCampaign) (adsv1.Campaign, error)
	Pause(ctx context.Context, req adsv1.CampaignAction) (adsv1.Campaign, error)
	Delete(ctx context.Context, req adsv1.CampaignAction) (adsv1.Campaign, error)
	Balance(ctx context.Context, user string) (walletv1.BalanceReply, error)
	// Readiness asks whether the member-bot covers the campaign's channel;
	// recheck skips the service's one-minute cache.
	Readiness(ctx context.Context, user string, id int64, recheck bool) (adsv1.Readiness, error)
	// CampaignReport is the advertiser's report of one campaign of theirs;
	// SharedReport is the read-only copy, for anyone while it is shared.
	CampaignReport(ctx context.Context, user string, campaign int64) (adsv1.Report, error)
	SharedReport(ctx context.Context, id string) (adsv1.Report, error)
}

// NATS is Ads over a NATS connection.
type NATS struct {
	conn   *natsx.Conn
	caller adsv1.Caller
}

// NewNATS builds the client; serviceKey is servicekey.Derive(master, id).
func NewNATS(conn *natsx.Conn, serviceID, serviceKey string) (*NATS, error) {
	c := adsv1.Caller{ServiceID: serviceID, ServiceKey: serviceKey}
	if conn == nil {
		return nil, fmt.Errorf("botui: a NATS connection is required")
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &NATS{conn: conn, caller: c}, nil
}

func (n *NATS) MyCampaigns(ctx context.Context, user string) ([]adsv1.Campaign, error) {
	l, err := natsx.Request[adsv1.ForUser, adsv1.CampaignList](ctx, n.conn, adsv1.SubjMyCampaigns, adsv1.ForUser{Caller: n.caller, User: user})
	return l.Items, err
}

func (n *NATS) Create(ctx context.Context, req adsv1.CreateCampaign) (adsv1.Campaign, error) {
	req.Caller = n.caller
	if err := req.Validate(); err != nil {
		return adsv1.Campaign{}, err
	}
	return natsx.Request[adsv1.CreateCampaign, adsv1.Campaign](ctx, n.conn, adsv1.SubjCreateCampaign, req)
}

func (n *NATS) Fund(ctx context.Context, req adsv1.FundCampaign) (adsv1.Campaign, error) {
	req.Caller = n.caller
	if err := req.Validate(); err != nil {
		return adsv1.Campaign{}, err
	}
	return natsx.Request[adsv1.FundCampaign, adsv1.Campaign](ctx, n.conn, adsv1.SubjFundCampaign, req)
}

func (n *NATS) Pause(ctx context.Context, req adsv1.CampaignAction) (adsv1.Campaign, error) {
	req.Caller = n.caller
	return natsx.Request[adsv1.CampaignAction, adsv1.Campaign](ctx, n.conn, adsv1.SubjPauseCampaign, req)
}

func (n *NATS) Delete(ctx context.Context, req adsv1.CampaignAction) (adsv1.Campaign, error) {
	req.Caller = n.caller
	return natsx.Request[adsv1.CampaignAction, adsv1.Campaign](ctx, n.conn, adsv1.SubjDeleteCampaign, req)
}

func (n *NATS) Balance(ctx context.Context, user string) (walletv1.BalanceReply, error) {
	id, ok := strings.CutPrefix(user, "user:")
	if !ok {
		return walletv1.BalanceReply{}, fmt.Errorf("botui: user must be \"user:<id>\"")
	}
	p := walletv1.Party{Kind: "user", ID: id}
	if err := p.Validate(); err != nil {
		return walletv1.BalanceReply{}, err
	}
	return natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](ctx, n.conn, walletv1.SubjBalance,
		walletv1.BalanceRequest{Caller: walletv1.Caller{ServiceID: n.caller.ServiceID, ServiceKey: n.caller.ServiceKey}, Party: p})
}

func (n *NATS) Readiness(ctx context.Context, user string, id int64, recheck bool) (adsv1.Readiness, error) {
	return natsx.Request[adsv1.ReadinessRequest, adsv1.Readiness](ctx, n.conn, adsv1.SubjReadiness,
		adsv1.ReadinessRequest{Caller: n.caller, User: user, ID: id, Recheck: recheck})
}

func (n *NATS) CampaignReport(ctx context.Context, user string, campaign int64) (adsv1.Report, error) {
	l, err := natsx.Request[adsv1.ReportsRequest, adsv1.ReportList](ctx, n.conn, adsv1.SubjReports,
		adsv1.ReportsRequest{Caller: n.caller, User: user, Campaign: campaign})
	if err != nil {
		return adsv1.Report{}, err
	}
	if len(l.Items) == 0 {
		return adsv1.Report{}, errorsv1.New(errorsv1.CodeNotFound, "no report")
	}
	return natsx.Request[adsv1.ReportRequest, adsv1.Report](ctx, n.conn, adsv1.SubjReport,
		adsv1.ReportRequest{Caller: n.caller, User: user, ID: l.Items[0].ID})
}

func (n *NATS) SharedReport(ctx context.Context, id string) (adsv1.Report, error) {
	req := adsv1.ReportRequest{Caller: n.caller, ID: id, Shared: true}
	if err := req.Validate(); err != nil {
		return adsv1.Report{}, errorsv1.New(errorsv1.CodeNotFound, "no report")
	}
	return natsx.Request[adsv1.ReportRequest, adsv1.Report](ctx, n.conn, adsv1.SubjReport, req)
}
