package tg

import "context"

// richMessage is InputRichMessage (Bot API 10.1) in its HTML form.
func richMessage(html string, rtl bool) map[string]any {
	return map[string]any{"html": html, "is_rtl": rtl}
}

// SendRichMessage sends a rich message: tables, headings, folding sections.
// markup may be nil.
func (c *Client) SendRichMessage(ctx context.Context, chatID int64, html string, rtl bool, markup any) (Message, error) {
	params := map[string]any{"chat_id": chatID, "rich_message": richMessage(html, rtl)}
	if markup != nil {
		params["reply_markup"] = markup
	}
	var m Message
	err := c.call(ctx, "sendRichMessage", params, &m)
	return m, err
}

// EditMessageRich turns a text or rich message the bot sent into this one.
func (c *Client) EditMessageRich(ctx context.Context, chatID, messageID int64, html string, rtl bool, keyboard *InlineKeyboardMarkup) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID, "rich_message": richMessage(html, rtl)}
	if keyboard != nil {
		params["reply_markup"] = keyboard
	}
	return c.call(ctx, "editMessageText", params, nil)
}

// SendRichReply is SendRichMessage as a reply to the message replyTo (0: no
// reply).
func (c *Client) SendRichReply(ctx context.Context, chatID, replyTo int64, html string, rtl bool, markup *InlineKeyboardMarkup) (Message, error) {
	params := map[string]any{"chat_id": chatID, "rich_message": richMessage(html, rtl)}
	if replyTo != 0 {
		params["reply_parameters"] = map[string]any{"message_id": replyTo}
	}
	if markup != nil {
		params["reply_markup"] = markup
	}
	var m Message
	err := c.call(ctx, "sendRichMessage", params, &m)
	return m, err
}
