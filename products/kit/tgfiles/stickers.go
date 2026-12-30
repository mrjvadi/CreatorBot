package tgfiles

import "context"

// Sticker is the part of the Bot API's Sticker a custom emoji needs.
type Sticker struct {
	FileID          string `json:"file_id"`
	Type            string `json:"type"` // "custom_emoji" for the ones we keep
	IsAnimated      bool   `json:"is_animated"`
	IsVideo         bool   `json:"is_video"`
	Emoji           string `json:"emoji"`
	SetName         string `json:"set_name"`
	CustomEmojiID   string `json:"custom_emoji_id"`
	NeedsRepainting bool   `json:"needs_repainting"`
	Thumbnail       *struct {
		FileID string `json:"file_id"`
	} `json:"thumbnail"`
}

// StickerSet is a set and its stickers.
type StickerSet struct {
	Name        string    `json:"name"`
	Title       string    `json:"title"`
	StickerType string    `json:"sticker_type"`
	Stickers    []Sticker `json:"stickers"`
}

// CustomEmojiStickers looks up at most 200 custom emoji ids.
func (c *Client) CustomEmojiStickers(ctx context.Context, ids []string) ([]Sticker, error) {
	var out []Sticker
	err := c.json(ctx, "getCustomEmojiStickers", map[string]any{"custom_emoji_ids": ids}, &out)
	return out, err
}

// StickerSet reads one set by its name.
func (c *Client) StickerSet(ctx context.Context, name string) (StickerSet, error) {
	var out StickerSet
	err := c.json(ctx, "getStickerSet", map[string]any{"name": name}, &out)
	return out, err
}
