package tg

import (
	"context"
	"time"
)

// PinChatMessage pins a message. silent suppresses the notification.
func (c *Client) PinChatMessage(ctx context.Context, chatID, messageID int64, silent bool) error {
	return c.call(ctx, "pinChatMessage", map[string]any{
		"chat_id": chatID, "message_id": messageID, "disable_notification": silent,
	}, nil)
}

// UnpinChatMessage unpins one message.
func (c *Client) UnpinChatMessage(ctx context.Context, chatID, messageID int64) error {
	return c.call(ctx, "unpinChatMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}

// InviteLinkOpts are the optional parameters of createChatInviteLink.
type InviteLinkOpts struct {
	Name               string    // 0-32 characters
	ExpireAt           time.Time // zero: never
	MemberLimit        int       // 1-99999; 0: unlimited
	CreatesJoinRequest bool
}

// CreateChatInviteLink makes a new invite link. The bot must be an admin of
// the chat with the right to invite.
func (c *Client) CreateChatInviteLink(ctx context.Context, chatID int64, o InviteLinkOpts) (ChatInviteLink, error) {
	params := map[string]any{"chat_id": chatID}
	if o.Name != "" {
		params["name"] = o.Name
	}
	if !o.ExpireAt.IsZero() {
		params["expire_date"] = o.ExpireAt.Unix()
	}
	if o.MemberLimit > 0 {
		params["member_limit"] = o.MemberLimit
	}
	if o.CreatesJoinRequest {
		params["creates_join_request"] = true
	}
	var l ChatInviteLink
	err := c.call(ctx, "createChatInviteLink", params, &l)
	return l, err
}

// RevokeChatInviteLink revokes an invite link the bot created. Telegram
// answers with the revoked link; only links made by this bot can be revoked.
func (c *Client) RevokeChatInviteLink(ctx context.Context, chatID int64, link string) (ChatInviteLink, error) {
	var l ChatInviteLink
	err := c.call(ctx, "revokeChatInviteLink", map[string]any{"chat_id": chatID, "invite_link": link}, &l)
	return l, err
}
