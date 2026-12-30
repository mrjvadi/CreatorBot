package bot

import (
	"context"
	"os"
	"path"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/transfer"
)

// media is a file in a message.
type media struct {
	id, name string
	size     int64
}

// maxVoice is the largest voice message written down.
const maxVoice = 5 << 20

// mediaOf is the file of m that a link can be made of.
func mediaOf(m *tg.Message) *media {
	if m == nil {
		return nil
	}
	kind, ref, ok := tg.Extract(m)
	if !ok || kind == "sticker" {
		return nil
	}
	name := ref.FileName
	if name == "" {
		name = kind + map[string]string{"photo": ".jpg", "video": ".mp4", "video_note": ".mp4", "animation": ".mp4",
			"voice": ".ogg", "audio": ".mp3"}[kind]
	}
	return &media{id: ref.FileID, name: transfer.CleanName(name), size: ref.FileSize}
}

// kindOf is how Telegram is asked to show a file: what was asked for when its
// content allows it, else what the content is.
func kindOf(as string, f transfer.File) string {
	ct, _, _ := strings.Cut(f.Type, ";")
	natural := "document"
	switch {
	case (ct == "image/jpeg" || ct == "image/png" || ct == "image/webp") && f.Size <= photoMax:
		natural = "photo"
	case ct == "video/mp4":
		natural = "video"
	case ct == "audio/mpeg" || ct == "application/ogg" || strings.EqualFold(path.Ext(f.Name), ".m4a"):
		natural = "audio"
	}
	if as == "file" {
		return "document"
	}
	return natural
}

func openFile(p string) (*os.File, error) {
	in, err := os.Open(p) //nolint:gosec // a file of the temporary folder
	if err != nil {
		return nil, transfer.ErrFailed
	}
	return in, nil
}

// hear writes down a voice message, which then is the person's question.
func (b *Bot) hear(ctx context.Context, r request) (request, error) {
	raw, err := b.c.TG.DownloadFile(ctx, r.voice, maxVoice)
	if err != nil {
		return r, err
	}
	text, err := b.c.Providers.Transcribe(ctx, "voice.ogg", raw)
	if err != nil {
		return r, err
	}
	r.voice, r.text, r.own = "", clipRunes(text, maxMessage), true
	return r, nil
}
