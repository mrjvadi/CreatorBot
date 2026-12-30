package emojitest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mrjvadi/products/kit/tgfiles"
)

// Pictures is a Telegram whose emoji are the .webm (moving) and .webp (still)
// files of a folder, for a development panel that needs real ones: emoji 1 is
// the first file by name.
type Pictures struct{ Dir string }

func (p Pictures) files() []string {
	webm, _ := filepath.Glob(filepath.Join(p.Dir, "*.webm"))
	webp, _ := filepath.Glob(filepath.Join(p.Dir, "*.webp"))
	all := append(webm, webp...)
	slices.Sort(all)
	return all
}

// CustomEmojiStickers implements emojilib.Telegram.
func (p Pictures) CustomEmojiStickers(_ context.Context, ids []string) ([]tgfiles.Sticker, error) {
	files, alts := p.files(), []string{"⭐", "🔥", "✅", "🎁", "💎", "🚀"}
	var out []tgfiles.Sticker
	for _, id := range ids {
		if n, err := strconv.Atoi(id); err == nil && n >= 1 && n <= len(files) {
			out = append(out, tgfiles.Sticker{FileID: id, Type: "custom_emoji", CustomEmojiID: id, Emoji: alts[n%len(alts)],
				SetName: "Local", IsVideo: strings.HasSuffix(files[n-1], ".webm")})
		}
	}
	return out, nil
}

// StickerSet implements emojilib.Telegram: the whole folder is one set.
func (p Pictures) StickerSet(ctx context.Context, name string) (tgfiles.StickerSet, error) {
	ids := make([]string, len(p.files()))
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	stickers, err := p.CustomEmojiStickers(ctx, ids)
	return tgfiles.StickerSet{Name: name, Title: "Local", StickerType: "custom_emoji", Stickers: stickers}, err
}

// Download implements emojilib.Telegram.
func (p Pictures) Download(_ context.Context, id string, _ int64) ([]byte, error) {
	files := p.files()
	n, err := strconv.Atoi(id)
	if err != nil || n < 1 || n > len(files) {
		return nil, fmt.Errorf("emojitest: no picture %q", id)
	}
	return os.ReadFile(filepath.Clean(files[n-1]))
}
