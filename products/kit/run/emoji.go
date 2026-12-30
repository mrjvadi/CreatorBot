package run

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/features"
)

// Switches is what CustomEmoji asks; *features.Service is one.
type Switches interface {
	On(ctx context.Context, key string) bool
}

// CustomEmoji puts the owner's emoji pack into everything this client sends
// and edits, while the features.CustomEmoji switch is on. Until the pack is
// uploaded (pack.json holds no id) nothing changes.
func CustomEmoji(c *tg.Client, switches Switches, log *slog.Logger) {
	wearPack(c, emoji.Default(), switches, log)
}

// wearPack wraps the client with the pack's writer; around runs outside it, a
// client keeping one middleware only.
func wearPack(c *tg.Client, p emoji.Pack, switches Switches, log *slog.Logger, around ...tg.Middleware) {
	w := emoji.NewWriter(p)
	w.Log = log
	w.Enabled = func(ctx context.Context) bool { return switches.On(ctx, features.CustomEmojiKey) }
	m := tg.Middleware(w.Middleware)
	for _, outer := range around {
		m = chain(outer, m)
	}
	c.Wrap(m)
}

func chain(outer, inner tg.Middleware) tg.Middleware {
	return func(ctx context.Context, method string, body []byte, send tg.Send) (json.RawMessage, error) {
		return outer(ctx, method, body, func(ctx context.Context, b []byte) (json.RawMessage, error) {
			return inner(ctx, method, b, send)
		})
	}
}
