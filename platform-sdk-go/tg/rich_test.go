package tg

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRichMessageParameters(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		return 200, `{"ok":true,"result":{"message_id":7}}`
	}}
	srv, c := f.serve()
	defer srv.Close()
	ctx := context.Background()
	kb := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "x", CallbackData: "d"}}}}

	m, err := c.SendRichMessage(ctx, 1<<32, "<p>a</p>", true, nil)
	if err != nil || m.MessageID != 7 {
		t.Fatal(m, err)
	}
	want := `{"chat_id":4294967296,"rich_message":{"html":"<p>a</p>","is_rtl":true}}`
	if got := normal(t, f.last); got != normal(t, decode(t, want)) {
		t.Fatal(got)
	}

	if err := c.EditMessageRich(ctx, 1, 7, "<p>b</p>", false, nil); err != nil {
		t.Fatal(err)
	}
	if f.calls[1] != "editMessageText" || f.last["reply_markup"] != nil || f.last["text"] != nil {
		t.Fatal(f.calls, f.last)
	}
	if err := c.EditMessageRich(ctx, 1, 7, "<p>b</p>", false, kb); err != nil || f.last["reply_markup"] == nil {
		t.Fatal(err, f.last)
	}
}

func decode(t *testing.T, s string) (out map[string]any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func normal(t *testing.T, v map[string]any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
