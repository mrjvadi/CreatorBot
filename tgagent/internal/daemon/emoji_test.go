package daemon

import (
	"context"
	"testing"

	"github.com/gotd/td/tg"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
)

// The emoji search is off until an account lists its caller, and even then it
// reaches nothing but the emoji tools.
func TestTheEmojiSearchCallerIsOffUntilListed(t *testing.T) {
	e := newEnv(t)
	c := e.client
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"me"})

	_, err := e.call(c, tgagentv1.CallerEmojiSearch, "", "featured_emoji_sets", map[string]any{})
	if err == nil || errorsv1.Reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("an unlisted search must be refused, got %v", err)
	}

	e.addAccount("search", []string{tgagentv1.CallerEmojiSearch}, []string{"me"})
	for _, tool := range []string{"get_me", "list_dialogs", "send_message"} {
		for _, account := range []string{"", "search"} {
			if _, err := e.call(c, tgagentv1.CallerEmojiSearch, account, tool, map[string]any{}); errorsv1.Reason(err) != tgagentv1.ReasonCallerNotAllowed {
				t.Errorf("%s on %q: the search caller must be refused, got %v", tool, account, err)
			}
		}
	}
	if _, err := e.call(c, "tgagent-mcp", "", "featured_emoji_sets", map[string]any{}); err == nil {
		t.Error("another caller must still name its account")
	}
	out, err := e.call(c, tgagentv1.CallerEmojiSearch, "", "featured_emoji_sets", map[string]any{})
	if err != nil {
		t.Fatalf("a listed search was refused: %v", err)
	}
	sets, _ := out["sets"].([]any)
	if len(sets) != 1 || sets[0].(map[string]any)["name"] != "Cats" || sets[0].(map[string]any)["cover"] != "7" {
		t.Errorf("only custom emoji sets with their covers: %v", out)
	}
}

func (f *fakeRPC) MessagesGetFeaturedEmojiStickers(context.Context, int64) (tg.MessagesFeaturedStickersClass, error) {
	return &tg.MessagesFeaturedStickers{Sets: []tg.StickerSetCoveredClass{
		&tg.StickerSetCovered{Set: tg.StickerSet{Emojis: true, ShortName: "Cats", Title: "Cats", Count: 2}, Cover: &tg.Document{ID: 7}},
		&tg.StickerSetNoCovered{Set: tg.StickerSet{ShortName: "NotEmoji"}},
	}}, nil
}
