// Package emojitest proves a product's custom emoji switch: switched off, the
// messages go out unchanged.
package emojitest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"

	"github.com/mrjvadi/products/kit/features"
)

// Switched runs the check against the product's own switches, built over its
// settings as the bot builds them.
func Switched(t *testing.T, sw *features.Service) {
	t.Helper()
	ctx := context.Background()
	pack := emoji.Default()
	pack.Entries = append([]emoji.Entry(nil), pack.Entries...)
	for i := range pack.Entries {
		pack.Entries[i].ID = "5368324170671202286"
	}
	// what kit/run.CustomEmoji hooks into the client
	w := emoji.NewWriter(pack)
	w.Enabled = func(ctx context.Context) bool { return sw.On(ctx, features.CustomEmojiKey) }
	var sent string
	send := func(_ context.Context, body []byte) (json.RawMessage, error) { //nolint:unparam // the shape of tg.Send
		sent = string(body)
		return json.RawMessage(`{}`), nil
	}
	rewritten := func() bool {
		body := []byte(`{"chat_id":7,"text":"✅ done","parse_mode":"HTML"}`)
		if _, err := w.Middleware(ctx, "sendMessage", body, send); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(sent, "tg-emoji")
	}
	if !rewritten() {
		t.Fatal("on by default, yet nothing is rewritten")
	}
	if err := sw.Change(ctx, features.CustomEmojiKey, features.ValueOff); err != nil {
		t.Fatal(err)
	}
	if rewritten() {
		t.Fatal("switched off, still rewriting")
	}
}
