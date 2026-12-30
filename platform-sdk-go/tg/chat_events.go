package tg

import "context"

// ChatJoinRequest is a user asking to join a chat that approves its members
// (https://core.telegram.org/bots/api#chatjoinrequest). It is an event only:
// requests made before the bot could see them are not retrievable.
type ChatJoinRequest struct {
	Chat       Chat            `json:"chat"`
	From       User            `json:"from"`
	UserChatID int64           `json:"user_chat_id"`
	Date       int64           `json:"date"` // unix seconds
	Bio        string          `json:"bio,omitempty"`
	InviteLink *ChatInviteLink `json:"invite_link,omitempty"`
}

// LeaveChat makes the bot leave a group, supergroup or channel.
func (c *Client) LeaveChat(ctx context.Context, chatID int64) error {
	return c.call(ctx, "leaveChat", map[string]any{"chat_id": chatID}, nil)
}

// GetChatMemberCount returns how many members a chat has.
func (c *Client) GetChatMemberCount(ctx context.Context, chatID int64) (int, error) {
	var n int
	err := c.call(ctx, "getChatMemberCount", map[string]any{"chat_id": chatID}, &n)
	return n, err
}

// EditMessageReplyMarkup changes only the buttons of a message the bot sent.
// A nil keyboard removes them.
func (c *Client) EditMessageReplyMarkup(ctx context.Context, chatID, messageID int64, keyboard *InlineKeyboardMarkup) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID}
	if keyboard != nil {
		params["reply_markup"] = keyboard
	}
	return c.call(ctx, "editMessageReplyMarkup", params, nil)
}
