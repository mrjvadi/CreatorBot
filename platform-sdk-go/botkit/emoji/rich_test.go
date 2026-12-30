package emoji

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// richAnswers answers like Telegram does for a rich message: blocks, no
// entities.
func richAnswers(t *testing.T, custom bool) (*tg.Client, *Writer, *[]string) {
	t.Helper()
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, escaped(string(raw)))
		var text any = "x"
		if _, id, found := strings.Cut(string(raw), `emoji-id=\"`); found && custom {
			id, _, _ = strings.Cut(id, `\"`)
			text = []any{map[string]any{"type": "custom_emoji", "custom_emoji_id": id, "alternative_text": "✅"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 1,
			"chat":         map[string]any{"id": 1, "type": "private"},
			"rich_message": map[string]any{"blocks": []any{map[string]any{"type": "paragraph", "text": text}}}}})
	}))
	t.Cleanup(srv.Close)
	c, err := tg.New("1:x", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	w := NewWriter(uploaded(t))
	c.Wrap(w.Middleware)
	return c, w, &bodies
}

func TestARichMessageGetsTheCustomEmoji(t *testing.T) {
	c, w, bodies := richAnswers(t, true)
	ctx := context.Background()
	html := `<h3>✅ شد</h3><table><tr><td><code>✅</code></td></tr></table><tg-math>✅</tg-math>`
	if _, err := c.SendRichMessage(ctx, 1, html, true, kb()); err != nil {
		t.Fatal(err)
	}
	got := (*bodies)[0]
	if strings.Count(got, hasText) != 1 || !strings.Contains(got, `<code>✅</code>`) || !strings.Contains(got, `"is_rtl":true`) {
		t.Fatal(got)
	}
	if w.Permission() != Allowed {
		t.Fatal("an emoji in the answer's blocks proves the permission")
	}
	if err := c.EditMessageRich(ctx, 1, 1, "<p>✅ شد</p>", true, kb()); err != nil {
		t.Fatal(err)
	}
	if got := (*bodies)[1]; !strings.Contains(got, hasText) || !strings.Contains(got, hasIcon) {
		t.Fatal(got)
	}
}

func TestARichAnswerWithoutTheEmojiIsNotARefusal(t *testing.T) {
	c, w, _ := richAnswers(t, false)
	if _, err := c.SendRichMessage(context.Background(), 1, "<p>✅ شد</p>", true, nil); err != nil {
		t.Fatal(err)
	}
	if w.Permission() != Unknown {
		t.Fatal(w.Permission())
	}
}
