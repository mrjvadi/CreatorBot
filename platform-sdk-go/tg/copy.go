package tg

import (
	"context"
	"fmt"
)

// MessageID is what copyMessage(s) returns: only the new message's id, never
// a file_id (BOTAPI_FACTS.md).
type MessageID struct {
	MessageID int64 `json:"message_id"`
}

// CopyOpts are the optional parameters of copyMessage.
type CopyOpts struct {
	Caption          string // replaces the original caption when CaptionSet
	CaptionSet       bool
	ParseMode        string
	CaptionEntities  []MessageEntity
	ShowCaptionAbove bool
	ProtectContent   bool
	ReplyMarkup      *InlineKeyboardMarkup
	// ReplyTo, when not 0, makes the copy a reply to that message of the same
	// chat; a reply to a message that is gone is still sent.
	ReplyTo int64
}

// CopyMessage copies one message without the "forwarded from" header.
func (c *Client) CopyMessage(ctx context.Context, chatID, fromChatID, messageID int64, o CopyOpts) (MessageID, error) {
	params := map[string]any{"chat_id": chatID, "from_chat_id": fromChatID, "message_id": messageID}
	if o.CaptionSet {
		params["caption"] = o.Caption
		switch {
		case len(o.CaptionEntities) > 0:
			params["caption_entities"] = o.CaptionEntities
		case o.ParseMode != "":
			params["parse_mode"] = o.ParseMode
		}
	}
	if o.ShowCaptionAbove {
		params["show_caption_above_media"] = true
	}
	if o.ProtectContent {
		params["protect_content"] = true
	}
	if o.ReplyMarkup != nil {
		params["reply_markup"] = o.ReplyMarkup
	}
	if o.ReplyTo != 0 {
		params["reply_parameters"] = map[string]any{"message_id": o.ReplyTo, "allow_sending_without_reply": true}
	}
	var out MessageID
	err := c.call(ctx, "copyMessage", params, &out)
	return out, err
}

// checkIDs enforces what copyMessages/forwardMessages require: 1..100 ids,
// strictly increasing.
func checkIDs(method string, ids []int64) error {
	if len(ids) < 1 || len(ids) > 100 {
		return fmt.Errorf("tg: %s takes 1 to 100 message ids, not %d", method, len(ids))
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			return fmt.Errorf("tg: %s needs strictly increasing message ids", method)
		}
	}
	return nil
}

// CopyMessages copies up to 100 messages, keeping album grouping. It cannot
// carry a reply_markup.
func (c *Client) CopyMessages(ctx context.Context, chatID, fromChatID int64, ids []int64, protect bool) ([]MessageID, error) {
	if err := checkIDs("copyMessages", ids); err != nil {
		return nil, err
	}
	params := map[string]any{"chat_id": chatID, "from_chat_id": fromChatID, "message_ids": ids}
	if protect {
		params["protect_content"] = true
	}
	var out []MessageID
	err := c.call(ctx, "copyMessages", params, &out)
	return out, err
}

// ForwardMessage forwards one message with its "forwarded from" header.
func (c *Client) ForwardMessage(ctx context.Context, chatID, fromChatID, messageID int64, protect bool) (Message, error) {
	params := map[string]any{"chat_id": chatID, "from_chat_id": fromChatID, "message_id": messageID}
	if protect {
		params["protect_content"] = true
	}
	var m Message
	err := c.call(ctx, "forwardMessage", params, &m)
	return m, err
}

// ForwardSilently is ForwardMessage without a notification sound, for a bot
// that forwards in order to read a message and not to be noticed.
func (c *Client) ForwardSilently(ctx context.Context, chatID, fromChatID, messageID int64) (Message, error) {
	var m Message
	err := c.call(ctx, "forwardMessage", map[string]any{
		"chat_id": chatID, "from_chat_id": fromChatID, "message_id": messageID, "disable_notification": true,
	}, &m)
	return m, err
}

// ForwardMessages forwards up to 100 messages, keeping album grouping.
func (c *Client) ForwardMessages(ctx context.Context, chatID, fromChatID int64, ids []int64, protect bool) ([]MessageID, error) {
	if err := checkIDs("forwardMessages", ids); err != nil {
		return nil, err
	}
	params := map[string]any{"chat_id": chatID, "from_chat_id": fromChatID, "message_ids": ids}
	if protect {
		params["protect_content"] = true
	}
	var out []MessageID
	err := c.call(ctx, "forwardMessages", params, &out)
	return out, err
}
