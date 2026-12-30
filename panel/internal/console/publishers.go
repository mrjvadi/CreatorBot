package console

import (
	"context"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
)

// Publishers is what the hub asks of the ads service about channel and group
// publishers and the platform-wide verification: the operator's review,
// pricing, bans, verification and audit, and the chat owner's own view. The
// Ads client implements it; a hub whose Ads does not leaves these routes off.
type Publishers interface {
	// Operator.
	PublisherChats(ctx context.Context, req adsv1.PublisherListRequest) (adsv1.PublisherChatList, error)
	PublisherChat(ctx context.Context, chatID int64) (adsv1.PublisherChatDetail, error)
	PublisherReview(ctx context.Context, req adsv1.PublisherDecide) (publisherv1.Chat, error)
	PublisherUpdate(ctx context.Context, req adsv1.PublisherUpdate) (publisherv1.Chat, error)
	GroupTiers(ctx context.Context) (adsv1.GroupTierTable, error)
	SaveGroupTiers(ctx context.Context, t adsv1.GroupTierTable) (adsv1.GroupTierTable, error)
	Ban(ctx context.Context, req adsv1.BanRequest) (adsv1.Ban, error)
	Unban(ctx context.Context, req adsv1.BanRequest) (adsv1.Ban, error)
	Bans(ctx context.Context, req adsv1.BansRequest) (adsv1.BanList, error)
	VerifySource(ctx context.Context, req adsv1.VerifySourceRequest) (adsv1.SourceVerification, error)
	VerifyUser(ctx context.Context, req adsv1.VerifyUserRequest) (adsv1.UserVerification, error)
	Audit(ctx context.Context, req adsv1.AuditRequest) (adsv1.AuditPage, error)

	// The chat owner's side; user is always the signed-in person.
	MyChats(ctx context.Context, user string) (adsv1.MyChatList, error)
	MyChatUpdate(ctx context.Context, req adsv1.MyChatUpdate) (adsv1.MyChat, error)
	MyEarnings(ctx context.Context, user string) (adsv1.MyEarnings, error)
}

var _ Publishers = (*Client)(nil)

func (c *Client) PublisherChats(ctx context.Context, req adsv1.PublisherListRequest) (adsv1.PublisherChatList, error) {
	req.Caller = c.ads()
	return ask[adsv1.PublisherListRequest, adsv1.PublisherChatList](ctx, c, adsv1.SubjPublisherChats, req)
}

func (c *Client) PublisherChat(ctx context.Context, chatID int64) (adsv1.PublisherChatDetail, error) {
	return ask[adsv1.PublisherChatRequest, adsv1.PublisherChatDetail](ctx, c, adsv1.SubjPublisherChat, adsv1.PublisherChatRequest{Caller: c.ads(), ChatID: chatID})
}

func (c *Client) PublisherReview(ctx context.Context, req adsv1.PublisherDecide) (publisherv1.Chat, error) {
	req.Caller = c.ads()
	return ask[adsv1.PublisherDecide, publisherv1.Chat](ctx, c, adsv1.SubjPublisherDecide, req)
}

func (c *Client) PublisherUpdate(ctx context.Context, req adsv1.PublisherUpdate) (publisherv1.Chat, error) {
	req.Caller = c.ads()
	return ask[adsv1.PublisherUpdate, publisherv1.Chat](ctx, c, adsv1.SubjPublisherUpdate, req)
}

func (c *Client) GroupTiers(ctx context.Context) (adsv1.GroupTierTable, error) {
	return ask[adsv1.AdminRequest, adsv1.GroupTierTable](ctx, c, adsv1.SubjGroupTiers, adsv1.AdminRequest{Caller: c.ads()})
}

func (c *Client) SaveGroupTiers(ctx context.Context, t adsv1.GroupTierTable) (adsv1.GroupTierTable, error) {
	return ask[adsv1.SaveGroupTiers, adsv1.GroupTierTable](ctx, c, adsv1.SubjSaveGroupTiers, adsv1.SaveGroupTiers{Caller: c.ads(), Table: t})
}

func (c *Client) Ban(ctx context.Context, req adsv1.BanRequest) (adsv1.Ban, error) {
	req.Caller = c.ads()
	return ask[adsv1.BanRequest, adsv1.Ban](ctx, c, adsv1.SubjBan, req)
}

func (c *Client) Unban(ctx context.Context, req adsv1.BanRequest) (adsv1.Ban, error) {
	req.Caller = c.ads()
	return ask[adsv1.BanRequest, adsv1.Ban](ctx, c, adsv1.SubjUnban, req)
}

func (c *Client) Bans(ctx context.Context, req adsv1.BansRequest) (adsv1.BanList, error) {
	req.Caller = c.ads()
	return ask[adsv1.BansRequest, adsv1.BanList](ctx, c, adsv1.SubjBans, req)
}

func (c *Client) VerifySource(ctx context.Context, req adsv1.VerifySourceRequest) (adsv1.SourceVerification, error) {
	req.Caller = c.ads()
	return ask[adsv1.VerifySourceRequest, adsv1.SourceVerification](ctx, c, adsv1.SubjVerifySource, req)
}

func (c *Client) VerifyUser(ctx context.Context, req adsv1.VerifyUserRequest) (adsv1.UserVerification, error) {
	req.Caller = c.ads()
	return ask[adsv1.VerifyUserRequest, adsv1.UserVerification](ctx, c, adsv1.SubjVerifyUser, req)
}

func (c *Client) Audit(ctx context.Context, req adsv1.AuditRequest) (adsv1.AuditPage, error) {
	req.Caller = c.ads()
	return ask[adsv1.AuditRequest, adsv1.AuditPage](ctx, c, adsv1.SubjAudit, req)
}

func (c *Client) MyChats(ctx context.Context, user string) (adsv1.MyChatList, error) {
	return ask[adsv1.MyChatsRequest, adsv1.MyChatList](ctx, c, adsv1.SubjMyChats, adsv1.MyChatsRequest{Caller: c.ads(), User: user})
}

func (c *Client) MyChatUpdate(ctx context.Context, req adsv1.MyChatUpdate) (adsv1.MyChat, error) {
	req.Caller = c.ads()
	return ask[adsv1.MyChatUpdate, adsv1.MyChat](ctx, c, adsv1.SubjMyChatUpdate, req)
}

func (c *Client) MyEarnings(ctx context.Context, user string) (adsv1.MyEarnings, error) {
	return ask[adsv1.MyChatsRequest, adsv1.MyEarnings](ctx, c, adsv1.SubjMyEarnings, adsv1.MyChatsRequest{Caller: c.ads(), User: user})
}
