package tg

import (
	"context"
	"fmt"
)

// MessageEntity is one formatted span of a text or caption
// (https://core.telegram.org/bots/api#messageentity). Offset and Length are in
// UTF-16 code units, as Telegram counts them.
type MessageEntity struct {
	Type          string `json:"type"`
	Offset        int    `json:"offset"`
	Length        int    `json:"length"`
	URL           string `json:"url,omitempty"`
	Language      string `json:"language,omitempty"`
	CustomEmojiID string `json:"custom_emoji_id,omitempty"`
}

// SendOpts are the optional parameters of the send* methods. The zero value
// sends exactly what the plain SendFile/SendMessage sent before: no
// parse_mode, no entities, nothing protected.
type SendOpts struct {
	// ParseMode is "", "HTML" or "MarkdownV2". Ignored when CaptionEntities
	// is set (Telegram accepts one or the other).
	ParseMode string

	// CaptionEntities replaces ParseMode when the formatting was captured as
	// entities at upload.
	CaptionEntities []MessageEntity

	// ProtectContent forbids forwarding and saving the sent message.
	ProtectContent bool

	// ShowCaptionAbove puts the caption above the media. Telegram accepts it
	// on photo, video and animation only; it is dropped for other kinds.
	ShowCaptionAbove bool

	// ReplyMarkup is an inline keyboard under the message.
	ReplyMarkup *InlineKeyboardMarkup

	// Markup is any reply_markup (inline keyboard, ReplyKeyboardMarkup,
	// ReplyKeyboardRemove). When set it wins over ReplyMarkup. Used by
	// SendMessageOpts.
	Markup any

	// Cover is a video's cover image (file_id), sendVideo only.
	Cover string

	// ReplyTo is the message id to reply to; 0 means none.
	ReplyTo int64

	// NoLinkPreview stops Telegram fetching a preview of a link in the text.
	// SendMessageOpts only.
	NoLinkPreview bool
}

// apply writes the options into a send* parameter map for the given kind.
func (o SendOpts) apply(params map[string]any, kind string, hasCaption bool) {
	if hasCaption {
		switch {
		case len(o.CaptionEntities) > 0:
			params["caption_entities"] = o.CaptionEntities
		case o.ParseMode != "":
			params["parse_mode"] = o.ParseMode
		}
		if o.ShowCaptionAbove && (kind == "photo" || kind == "video" || kind == "animation") {
			params["show_caption_above_media"] = true
		}
	}
	if o.ProtectContent {
		params["protect_content"] = true
	}
	if o.ReplyMarkup != nil {
		params["reply_markup"] = o.ReplyMarkup
	}
	if o.Cover != "" && kind == "video" {
		params["cover"] = o.Cover
	}
	if o.ReplyTo != 0 {
		params["reply_parameters"] = map[string]any{"message_id": o.ReplyTo}
	}
}

// SendFileOpts sends one stored file with options. SendFile is this with the
// zero SendOpts.
func (c *Client) SendFileOpts(ctx context.Context, chatID int64, kind, fileID, caption string, o SendOpts) (Message, error) {
	method, field := methodFor(kind)
	if method == "" {
		return Message{}, fmt.Errorf("tg: cannot send kind %q", kind)
	}
	params := map[string]any{"chat_id": chatID, field: fileID}
	has := caption != "" && kind != "sticker" && kind != "video_note"
	if has {
		params["caption"] = caption
	}
	o.apply(params, kind, has)
	var m Message
	err := c.call(ctx, method, params, &m)
	return m, err
}

// SendMessageOpts sends text with options. Unlike SendMessage it sends no
// parse_mode unless the options name one, so an admin's plain "<" or "&" is
// delivered as typed.
func (c *Client) SendMessageOpts(ctx context.Context, chatID int64, text string, o SendOpts) (Message, error) {
	params := map[string]any{"chat_id": chatID, "text": text}
	switch {
	case len(o.CaptionEntities) > 0:
		params["entities"] = o.CaptionEntities
	case o.ParseMode != "":
		params["parse_mode"] = o.ParseMode
	}
	if o.ProtectContent {
		params["protect_content"] = true
	}
	if o.Markup != nil {
		params["reply_markup"] = o.Markup
	} else if o.ReplyMarkup != nil {
		params["reply_markup"] = o.ReplyMarkup
	}
	if o.ReplyTo != 0 {
		params["reply_parameters"] = map[string]any{"message_id": o.ReplyTo}
	}
	if o.NoLinkPreview {
		params["link_preview_options"] = map[string]any{"is_disabled": true}
	}
	var m Message
	err := c.call(ctx, "sendMessage", params, &m)
	return m, err
}
