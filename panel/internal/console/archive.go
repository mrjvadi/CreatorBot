package console

import (
	"context"

	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"
)

// ArchiveAdmin is the operator's side of the shared media archive
// (archive/v1 admin subjects). Every request already names the operator in its
// Actor field; the hub fills it from the session, never from a browser field.
// A separate interface so a console without it turns the routes off with 501.
type ArchiveAdmin interface {
	ArchiveSources(ctx context.Context, req archivev1.SourcesRequest) (archivev1.SourcesReply, error)
	ArchiveSourceSave(ctx context.Context, req archivev1.SourceSaveRequest) (archivev1.SourceReply, error)
	ArchiveSourceState(ctx context.Context, req archivev1.SourceStateRequest) (archivev1.SourceReply, error)
	ArchiveBackfill(ctx context.Context, req archivev1.BackfillRequest) (archivev1.SourceReply, error)
	ArchiveItems(ctx context.Context, req archivev1.ItemsRequest) (archivev1.ItemsReply, error)
	ArchiveItemRetry(ctx context.Context, req archivev1.ItemRequest) (archivev1.ItemReply, error)
	ArchiveItemsReprocess(ctx context.Context, req archivev1.ReprocessRequest) (archivev1.ReprocessReply, error)
	ArchiveReviews(ctx context.Context, req archivev1.ReviewsRequest) (archivev1.ItemsReply, error)
	ArchiveReviewFix(ctx context.Context, req archivev1.ReviewFixRequest) (archivev1.ItemReply, error)
	ArchiveReviewApprove(ctx context.Context, req archivev1.ItemRequest) (archivev1.ItemReply, error)
	ArchiveReviewReject(ctx context.Context, req archivev1.ItemRequest) (archivev1.ItemReply, error)
	ArchiveAssets(ctx context.Context, req archivev1.AssetsRequest) (archivev1.AssetsReply, error)
	ArchiveWithdraw(ctx context.Context, req archivev1.WithdrawRequest) (archivev1.WithdrawReply, error)
	ArchiveStats(ctx context.Context, req archivev1.StatsRequest) (archivev1.StatsReply, error)
	ArchiveReviewGroups(ctx context.Context, req archivev1.ReviewGroupsRequest) (archivev1.ReviewGroupsReply, error)
	ArchiveGroupFix(ctx context.Context, req archivev1.GroupFixRequest) (archivev1.GroupFixReply, error)
	ArchiveGroupApprove(ctx context.Context, req archivev1.GroupDecideRequest) (archivev1.GroupDecideReply, error)
	ArchiveGroupReject(ctx context.Context, req archivev1.GroupDecideRequest) (archivev1.GroupDecideReply, error)
	ArchiveAssetGroups(ctx context.Context, req archivev1.AssetGroupsRequest) (archivev1.AssetGroupsReply, error)
}

var _ ArchiveAdmin = (*Client)(nil)

// validated is every archive request: it checks itself before it is sent.
type validated interface{ Validate() error }

func archiveAsk[Req validated, Res any](ctx context.Context, c *Client, subject string, req Req) (Res, error) {
	if err := req.Validate(); err != nil {
		var zero Res
		return zero, err
	}
	return ask[Req, Res](ctx, c, subject, req)
}

func (c *Client) ArchiveSources(ctx context.Context, r archivev1.SourcesRequest) (archivev1.SourcesReply, error) {
	return archiveAsk[archivev1.SourcesRequest, archivev1.SourcesReply](ctx, c, archivev1.SubjAdminSources, r)
}

func (c *Client) ArchiveSourceSave(ctx context.Context, r archivev1.SourceSaveRequest) (archivev1.SourceReply, error) {
	return archiveAsk[archivev1.SourceSaveRequest, archivev1.SourceReply](ctx, c, archivev1.SubjAdminSourceSave, r)
}

func (c *Client) ArchiveSourceState(ctx context.Context, r archivev1.SourceStateRequest) (archivev1.SourceReply, error) {
	return archiveAsk[archivev1.SourceStateRequest, archivev1.SourceReply](ctx, c, archivev1.SubjAdminSourceState, r)
}

func (c *Client) ArchiveBackfill(ctx context.Context, r archivev1.BackfillRequest) (archivev1.SourceReply, error) {
	return archiveAsk[archivev1.BackfillRequest, archivev1.SourceReply](ctx, c, archivev1.SubjAdminBackfill, r)
}

func (c *Client) ArchiveItems(ctx context.Context, r archivev1.ItemsRequest) (archivev1.ItemsReply, error) {
	return archiveAsk[archivev1.ItemsRequest, archivev1.ItemsReply](ctx, c, archivev1.SubjAdminItems, r)
}

func (c *Client) ArchiveItemRetry(ctx context.Context, r archivev1.ItemRequest) (archivev1.ItemReply, error) {
	return archiveAsk[archivev1.ItemRequest, archivev1.ItemReply](ctx, c, archivev1.SubjAdminItemRetry, r)
}

func (c *Client) ArchiveItemsReprocess(ctx context.Context, r archivev1.ReprocessRequest) (archivev1.ReprocessReply, error) {
	return archiveAsk[archivev1.ReprocessRequest, archivev1.ReprocessReply](ctx, c, archivev1.SubjAdminItemsReprocess, r)
}

func (c *Client) ArchiveReviews(ctx context.Context, r archivev1.ReviewsRequest) (archivev1.ItemsReply, error) {
	return archiveAsk[archivev1.ReviewsRequest, archivev1.ItemsReply](ctx, c, archivev1.SubjAdminReviews, r)
}

func (c *Client) ArchiveReviewFix(ctx context.Context, r archivev1.ReviewFixRequest) (archivev1.ItemReply, error) {
	return archiveAsk[archivev1.ReviewFixRequest, archivev1.ItemReply](ctx, c, archivev1.SubjAdminReviewFix, r)
}

func (c *Client) ArchiveReviewApprove(ctx context.Context, r archivev1.ItemRequest) (archivev1.ItemReply, error) {
	return archiveAsk[archivev1.ItemRequest, archivev1.ItemReply](ctx, c, archivev1.SubjAdminReviewApprove, r)
}

func (c *Client) ArchiveReviewReject(ctx context.Context, r archivev1.ItemRequest) (archivev1.ItemReply, error) {
	return archiveAsk[archivev1.ItemRequest, archivev1.ItemReply](ctx, c, archivev1.SubjAdminReviewReject, r)
}

func (c *Client) ArchiveAssets(ctx context.Context, r archivev1.AssetsRequest) (archivev1.AssetsReply, error) {
	return archiveAsk[archivev1.AssetsRequest, archivev1.AssetsReply](ctx, c, archivev1.SubjAdminAssets, r)
}

func (c *Client) ArchiveWithdraw(ctx context.Context, r archivev1.WithdrawRequest) (archivev1.WithdrawReply, error) {
	return archiveAsk[archivev1.WithdrawRequest, archivev1.WithdrawReply](ctx, c, archivev1.SubjAdminWithdraw, r)
}

func (c *Client) ArchiveStats(ctx context.Context, r archivev1.StatsRequest) (archivev1.StatsReply, error) {
	return archiveAsk[archivev1.StatsRequest, archivev1.StatsReply](ctx, c, archivev1.SubjAdminStats, r)
}

func (c *Client) ArchiveReviewGroups(ctx context.Context, r archivev1.ReviewGroupsRequest) (archivev1.ReviewGroupsReply, error) {
	return archiveAsk[archivev1.ReviewGroupsRequest, archivev1.ReviewGroupsReply](ctx, c, archivev1.SubjAdminReviewGroups, r)
}

func (c *Client) ArchiveGroupFix(ctx context.Context, r archivev1.GroupFixRequest) (archivev1.GroupFixReply, error) {
	return archiveAsk[archivev1.GroupFixRequest, archivev1.GroupFixReply](ctx, c, archivev1.SubjAdminGroupFix, r)
}

func (c *Client) ArchiveGroupApprove(ctx context.Context, r archivev1.GroupDecideRequest) (archivev1.GroupDecideReply, error) {
	return archiveAsk[archivev1.GroupDecideRequest, archivev1.GroupDecideReply](ctx, c, archivev1.SubjAdminGroupApprove, r)
}

func (c *Client) ArchiveGroupReject(ctx context.Context, r archivev1.GroupDecideRequest) (archivev1.GroupDecideReply, error) {
	return archiveAsk[archivev1.GroupDecideRequest, archivev1.GroupDecideReply](ctx, c, archivev1.SubjAdminGroupReject, r)
}

func (c *Client) ArchiveAssetGroups(ctx context.Context, r archivev1.AssetGroupsRequest) (archivev1.AssetGroupsReply, error) {
	return archiveAsk[archivev1.AssetGroupsRequest, archivev1.AssetGroupsReply](ctx, c, archivev1.SubjAdminAssetGroups, r)
}
