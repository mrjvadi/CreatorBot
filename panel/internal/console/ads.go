package console

import (
	"context"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
)

// Ads is what the hub asks of the ads service: the renter's side (a bot's
// category and earnings) and the operator's (campaigns, categories, the
// pricing policy, settlements).
type Ads interface {
	Categories(ctx context.Context) (adsv1.CategoryList, error)
	AdsInstance(ctx context.Context, instance, user string) (adsv1.Instance, error)
	SetCategory(ctx context.Context, instance, category, user string) (adsv1.Instance, error)
	Settlements(ctx context.Context, instance, user string, limit int) (adsv1.SettlementList, error)

	SaveCategory(ctx context.Context, c adsv1.Category) (adsv1.Category, error)
	Campaigns(ctx context.Context) (adsv1.CampaignList, error)
	SaveCampaign(ctx context.Context, c adsv1.Campaign) (adsv1.Campaign, error)
	AdsSettings(ctx context.Context) (adsv1.Settings, error)
	SaveAdsSettings(ctx context.Context, s adsv1.Settings, by string) (adsv1.Settings, error)
	AdsStats(ctx context.Context) (adsv1.Stats, error)
	SettleNow(ctx context.Context) (adsv1.SettleReply, error)
	ReleaseSettlement(ctx context.Context, id int64) (adsv1.Settlement, error)
	VoidSettlement(ctx context.Context, id int64) (adsv1.Settlement, error)

	// The advertiser's side: the same thing the ads bot offers in Telegram.
	MyCampaigns(ctx context.Context, user string) (adsv1.CampaignList, error)
	CreateCampaign(ctx context.Context, req adsv1.CreateCampaign) (adsv1.Campaign, error)
	FundCampaign(ctx context.Context, req adsv1.FundCampaign) (adsv1.Campaign, error)
	PauseCampaign(ctx context.Context, id int64, user string) (adsv1.Campaign, error)
	DeleteCampaign(ctx context.Context, id int64, user string) (adsv1.Campaign, error)
	DecideCampaign(ctx context.Context, id int64, approve bool, by, note string) (adsv1.Campaign, error)

	// CampaignReadiness says whether the member-bot covers a campaign's
	// channel and which bots to add. user set: the advertiser's own campaign
	// (the service checks the owner); empty: an operator. recheck skips the
	// service's one-minute cache.
	CampaignReadiness(ctx context.Context, id int64, user string, recheck bool) (adsv1.Readiness, error)
	// MemberPool lists the member-bot pool for operators.
	MemberPool(ctx context.Context) (adsv1.MemberPool, error)
}

var _ Ads = (*Client)(nil)

func (c *Client) ads() adsv1.Caller {
	return adsv1.Caller{ServiceID: c.caller.ServiceID, ServiceKey: c.caller.ServiceKey}
}

func (c *Client) Categories(ctx context.Context) (adsv1.CategoryList, error) {
	return ask[adsv1.AdminRequest, adsv1.CategoryList](ctx, c, adsv1.SubjCategories, adsv1.AdminRequest{Caller: c.ads()})
}

func (c *Client) AdsInstance(ctx context.Context, instance, user string) (adsv1.Instance, error) {
	return ask[adsv1.InstanceRequest, adsv1.Instance](ctx, c, adsv1.SubjInstance, adsv1.InstanceRequest{Caller: c.ads(), Instance: instance, User: user})
}

func (c *Client) SetCategory(ctx context.Context, instance, category, user string) (adsv1.Instance, error) {
	return ask[adsv1.SetCategory, adsv1.Instance](ctx, c, adsv1.SubjSetCategory, adsv1.SetCategory{Caller: c.ads(), Instance: instance, Category: category, User: user})
}

func (c *Client) Settlements(ctx context.Context, instance, user string, limit int) (adsv1.SettlementList, error) {
	return ask[adsv1.SettlementsRequest, adsv1.SettlementList](ctx, c, adsv1.SubjSettlements, adsv1.SettlementsRequest{Caller: c.ads(), Instance: instance, User: user, Limit: limit})
}

func (c *Client) SaveCategory(ctx context.Context, cat adsv1.Category) (adsv1.Category, error) {
	return ask[adsv1.SaveCategory, adsv1.Category](ctx, c, adsv1.SubjSaveCategory, adsv1.SaveCategory{Caller: c.ads(), Category: cat})
}

func (c *Client) Campaigns(ctx context.Context) (adsv1.CampaignList, error) {
	return ask[adsv1.AdminRequest, adsv1.CampaignList](ctx, c, adsv1.SubjCampaigns, adsv1.AdminRequest{Caller: c.ads()})
}

func (c *Client) SaveCampaign(ctx context.Context, cam adsv1.Campaign) (adsv1.Campaign, error) {
	return ask[adsv1.SaveCampaign, adsv1.Campaign](ctx, c, adsv1.SubjSaveCampaign, adsv1.SaveCampaign{Caller: c.ads(), Campaign: cam})
}

func (c *Client) AdsSettings(ctx context.Context) (adsv1.Settings, error) {
	return ask[adsv1.AdminRequest, adsv1.Settings](ctx, c, adsv1.SubjSettings, adsv1.AdminRequest{Caller: c.ads()})
}

// SaveAdsSettings saves the policy; by is the operator, for the audit log.
func (c *Client) SaveAdsSettings(ctx context.Context, s adsv1.Settings, by string) (adsv1.Settings, error) {
	return ask[adsv1.SaveSettings, adsv1.Settings](ctx, c, adsv1.SubjSaveSettings, adsv1.SaveSettings{Caller: c.ads(), Settings: s, By: by})
}

func (c *Client) AdsStats(ctx context.Context) (adsv1.Stats, error) {
	return ask[adsv1.AdminRequest, adsv1.Stats](ctx, c, adsv1.SubjStats, adsv1.AdminRequest{Caller: c.ads()})
}

func (c *Client) SettleNow(ctx context.Context) (adsv1.SettleReply, error) {
	return ask[adsv1.AdminRequest, adsv1.SettleReply](ctx, c, adsv1.SubjSettleNow, adsv1.AdminRequest{Caller: c.ads()})
}

func (c *Client) MyCampaigns(ctx context.Context, user string) (adsv1.CampaignList, error) {
	return ask[adsv1.ForUser, adsv1.CampaignList](ctx, c, adsv1.SubjMyCampaigns, adsv1.ForUser{Caller: c.ads(), User: user})
}

func (c *Client) CreateCampaign(ctx context.Context, req adsv1.CreateCampaign) (adsv1.Campaign, error) {
	req.Caller = c.ads()
	return ask[adsv1.CreateCampaign, adsv1.Campaign](ctx, c, adsv1.SubjCreateCampaign, req)
}

func (c *Client) FundCampaign(ctx context.Context, req adsv1.FundCampaign) (adsv1.Campaign, error) {
	req.Caller = c.ads()
	return ask[adsv1.FundCampaign, adsv1.Campaign](ctx, c, adsv1.SubjFundCampaign, req)
}

func (c *Client) PauseCampaign(ctx context.Context, id int64, user string) (adsv1.Campaign, error) {
	return ask[adsv1.CampaignAction, adsv1.Campaign](ctx, c, adsv1.SubjPauseCampaign, adsv1.CampaignAction{Caller: c.ads(), User: user, ID: id})
}

func (c *Client) DeleteCampaign(ctx context.Context, id int64, user string) (adsv1.Campaign, error) {
	return ask[adsv1.CampaignAction, adsv1.Campaign](ctx, c, adsv1.SubjDeleteCampaign, adsv1.CampaignAction{Caller: c.ads(), User: user, ID: id})
}

func (c *Client) DecideCampaign(ctx context.Context, id int64, approve bool, by, note string) (adsv1.Campaign, error) {
	return ask[adsv1.DecideCampaign, adsv1.Campaign](ctx, c, adsv1.SubjDecideCampaign, adsv1.DecideCampaign{Caller: c.ads(), ID: id, Approve: approve, By: by, Note: note})
}

func (c *Client) ReleaseSettlement(ctx context.Context, id int64) (adsv1.Settlement, error) {
	return ask[adsv1.SettlementAction, adsv1.Settlement](ctx, c, adsv1.SubjReleaseSettlement, adsv1.SettlementAction{Caller: c.ads(), ID: id})
}

func (c *Client) VoidSettlement(ctx context.Context, id int64) (adsv1.Settlement, error) {
	return ask[adsv1.SettlementAction, adsv1.Settlement](ctx, c, adsv1.SubjVoidSettlement, adsv1.SettlementAction{Caller: c.ads(), ID: id})
}

func (c *Client) CampaignReadiness(ctx context.Context, id int64, user string, recheck bool) (adsv1.Readiness, error) {
	return ask[adsv1.ReadinessRequest, adsv1.Readiness](ctx, c, adsv1.SubjReadiness, adsv1.ReadinessRequest{Caller: c.ads(), User: user, ID: id, Recheck: recheck})
}

func (c *Client) MemberPool(ctx context.Context) (adsv1.MemberPool, error) {
	return ask[adsv1.AdminRequest, adsv1.MemberPool](ctx, c, adsv1.SubjMemberPool, adsv1.AdminRequest{Caller: c.ads()})
}

// Creative fetches a view campaign's stored picture by its sha256, for the
// public /m/ads/ address. found is false when the ads service has no such
// picture.
func (c *Client) Creative(ctx context.Context, sha string) (img adsv1.CreativeImage, err error) {
	return ask[adsv1.CreativeGet, adsv1.CreativeImage](ctx, c, adsv1.SubjCreativeGet, adsv1.CreativeGet{Caller: c.ads(), SHA: sha})
}
