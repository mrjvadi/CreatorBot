package tg

import "context"

// SetMessageReaction puts one emoji reaction of the bot on a message. Telegram
// refuses an emoji the chat does not allow.
func (c *Client) SetMessageReaction(ctx context.Context, chatID, messageID int64, emoji string) error {
	return c.call(ctx, "setMessageReaction", map[string]any{
		"chat_id": chatID, "message_id": messageID,
		"reaction": []map[string]string{{"type": "emoji", "emoji": emoji}},
	}, nil)
}
