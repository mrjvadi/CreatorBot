package tg

import "context"

// EditMessageOpts is EditMessageText with options: ParseMode, ReplyMarkup and
// NoLinkPreview are read.
func (c *Client) EditMessageOpts(ctx context.Context, chatID, messageID int64, text string, o SendOpts) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text}
	switch {
	case len(o.CaptionEntities) > 0:
		params["entities"] = o.CaptionEntities
	case o.ParseMode != "":
		params["parse_mode"] = o.ParseMode
	}
	if o.ReplyMarkup != nil {
		params["reply_markup"] = o.ReplyMarkup
	}
	if o.NoLinkPreview {
		params["link_preview_options"] = map[string]any{"is_disabled": true}
	}
	return c.call(ctx, "editMessageText", params, nil)
}

// EditCaptionOpts replaces a media message's caption with its entities and
// keyboard; CaptionEntities and ReplyMarkup are read.
func (c *Client) EditCaptionOpts(ctx context.Context, chatID, messageID int64, caption string, o SendOpts) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID, "caption": caption}
	if len(o.CaptionEntities) > 0 {
		params["caption_entities"] = o.CaptionEntities
	}
	if o.ReplyMarkup != nil {
		params["reply_markup"] = o.ReplyMarkup
	}
	return c.call(ctx, "editMessageCaption", params, nil)
}
