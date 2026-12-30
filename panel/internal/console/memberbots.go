package console

import (
	"context"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
)

// MemberPoolAdmin is the operator's side of the member-bot pool (member/v1
// admin subjects). A separate interface so a console without it turns the
// routes off with 501.
type MemberPoolAdmin interface {
	MemberBots(ctx context.Context) (memberv1.PoolReply, error)
	MemberBotAdd(ctx context.Context, req memberv1.PoolAddRequest) (memberv1.PoolActionReply, error)
	MemberBotTest(ctx context.Context, req memberv1.PoolBotRequest) (memberv1.PoolActionReply, error)
	MemberBotPreview(ctx context.Context, req memberv1.PoolRemoveRequest) (memberv1.PoolPreviewReply, error)
	MemberBotRemove(ctx context.Context, req memberv1.PoolRemoveRequest) (memberv1.PoolActionReply, error)
	MemberBotSuggest(ctx context.Context, req memberv1.PoolSuggestRequest) (memberv1.PoolActionReply, error)
}

var _ MemberPoolAdmin = (*Client)(nil)

// MemberBots is the pool as memberbotd sees it.
func (c *Client) MemberBots(ctx context.Context) (memberv1.PoolReply, error) {
	return ask[memberv1.PoolRequest, memberv1.PoolReply](ctx, c, memberv1.SubjAdminPool, memberv1.PoolRequest{Caller: "panel"})
}

// MemberBotAdd adds a bot by its token.
func (c *Client) MemberBotAdd(ctx context.Context, r memberv1.PoolAddRequest) (memberv1.PoolActionReply, error) {
	return archiveAsk[memberv1.PoolAddRequest, memberv1.PoolActionReply](ctx, c, memberv1.SubjAdminPoolAdd, r)
}

// MemberBotTest asks Telegram whether a bot's token still works.
func (c *Client) MemberBotTest(ctx context.Context, r memberv1.PoolBotRequest) (memberv1.PoolActionReply, error) {
	return archiveAsk[memberv1.PoolBotRequest, memberv1.PoolActionReply](ctx, c, memberv1.SubjAdminPoolTest, r)
}

// MemberBotPreview says what removing a bot would lose.
func (c *Client) MemberBotPreview(ctx context.Context, r memberv1.PoolRemoveRequest) (memberv1.PoolPreviewReply, error) {
	return archiveAsk[memberv1.PoolRemoveRequest, memberv1.PoolPreviewReply](ctx, c, memberv1.SubjAdminPoolPreview, r)
}

// MemberBotRemove takes a bot out of the pool.
func (c *Client) MemberBotRemove(ctx context.Context, r memberv1.PoolRemoveRequest) (memberv1.PoolActionReply, error) {
	return archiveAsk[memberv1.PoolRemoveRequest, memberv1.PoolActionReply](ctx, c, memberv1.SubjAdminPoolRemove, r)
}

// MemberBotSuggest turns "offered to advertisers" on or off.
func (c *Client) MemberBotSuggest(ctx context.Context, r memberv1.PoolSuggestRequest) (memberv1.PoolActionReply, error) {
	return archiveAsk[memberv1.PoolSuggestRequest, memberv1.PoolActionReply](ctx, c, memberv1.SubjAdminPoolSuggest, r)
}
