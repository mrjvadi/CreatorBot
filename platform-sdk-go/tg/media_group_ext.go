package tg

import (
	"context"
	"fmt"
)

// InputMediaExt is an album item with the options InputMedia lacks.
type InputMediaExt struct {
	Type             string          `json:"type"` // photo, video, document, audio
	Media            string          `json:"media"`
	Caption          string          `json:"caption,omitempty"`
	ParseMode        string          `json:"parse_mode,omitempty"`
	CaptionEntities  []MessageEntity `json:"caption_entities,omitempty"`
	ShowCaptionAbove bool            `json:"show_caption_above_media,omitempty"`
	Cover            string          `json:"cover,omitempty"` // video only
}

// SendMediaGroupExt sends 2..10 items as one album, optionally protected.
// sendMediaGroup takes no reply_markup: buttons need a follow-up message.
func (c *Client) SendMediaGroupExt(ctx context.Context, chatID int64, media []InputMediaExt, protect bool) ([]Message, error) {
	if len(media) < 2 || len(media) > 10 {
		return nil, fmt.Errorf("tg: a media group holds 2 to 10 items, not %d", len(media))
	}
	params := map[string]any{"chat_id": chatID, "media": media}
	if protect {
		params["protect_content"] = true
	}
	var out []Message
	err := c.call(ctx, "sendMediaGroup", params, &out)
	return out, err
}
