package emojilib_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"unicode/utf16"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/emojilib"
	"github.com/mrjvadi/products/kit/tgfiles"
)

func message(ids ...string) *tg.Message {
	m := &tg.Message{}
	for _, id := range ids {
		m.Entities = append(m.Entities, tg.MessageEntity{Type: "custom_emoji", CustomEmojiID: id})
	}
	return m
}

func TestAMessagesEmojiAreKeptOnce(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := message("11", "11", "999")
	m.CaptionEntities = []tg.MessageEntity{{Type: "custom_emoji", CustomEmojiID: "12"}, {Type: "bold"}}
	if n, err := r.lib.Capture(ctx, 7, m); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if n, err := r.lib.Capture(ctx, 7, m); err != nil || n != 0 {
		t.Fatalf("kept twice: %d %v", n, err)
	}
	r.on = false
	r.tg.stickers["13"] = sticker("13", "✅", "")
	if n, err := r.lib.Capture(ctx, 7, message("13")); err != nil || n != 0 {
		t.Fatalf("captured while switched off: %d %v", n, err)
	}
}

func TestOnlyACustomEmojiSetLinkAddsASet(t *testing.T) {
	r := newRig(t)
	for _, good := range []string{"https://t.me/addemoji/Hot", "t.me/addemoji/Hot/", "tg://addemoji?set=Hot"} {
		if name, err := emojilib.ParseSetLink(good); err != nil || name != "Hot" {
			t.Fatal(good, name, err)
		}
	}
	for _, bad := range []string{"", "Hot", "https://evil.example/addemoji/Hot", "https://t.me@evil.example/addemoji/Hot",
		"https://t.me/addstickers/Hot", "https://t.me/addemoji/../x", "https://t.me/addemoji/a b", "file:///etc/passwd"} {
		if _, err := emojilib.ParseSetLink(bad); !errors.Is(err, emojilib.ErrBadLink) {
			t.Fatalf("%q was accepted", bad)
		}
	}
	r.want(t, "POST", "/api/emoji/sets", `{"link":"https://example.com/x"}`, 400, "bad_link")
	r.want(t, "POST", "/api/emoji/sets", `{"link":"t.me/addemoji/Missing"}`, 404, "emoji_not_found")
	r.want(t, "POST", "/api/emoji/sets", `{"link":"t.me/addemoji/Regular"}`, 400, "not_emoji_set")
	r.want(t, "POST", "/api/emoji/sets", `{"link":"t.me/addemoji/Hot"}`, 200, `"added":2`)
	r.want(t, "GET", "/api/emoji", "", 200, `"id":"11"`, `"groups":"unknown"`, `"on":true`)
}

func TestAFileIsServedOnlyWhenItIsWhatAnEmojiIs(t *testing.T) {
	r := newRig(t)
	w := r.call("GET", "/api/emoji/file/11", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(w.Code, w.Header())
	}
	cases := map[string]struct {
		s      tgfiles.Sticker
		data   []byte
		status int
	}{
		"21": {sticker("21", "🔥", ""), []byte("<html><script>x</script>"), 415},
		"22": {sticker("22", "🔥", ""), make([]byte, 600<<10), 415},
		"23": {tgfiles.Sticker{FileID: "f23", Type: "custom_emoji", Emoji: "🔥", CustomEmojiID: "23", IsAnimated: true}, []byte("\x1f\x8bbroken"), 415},
		"24": {tgfiles.Sticker{FileID: "f24", Type: "custom_emoji", Emoji: "🔥", CustomEmojiID: "24", IsAnimated: true}, packed("[" + string(make([]byte, 2<<20))), 415},
		"25": {tgfiles.Sticker{FileID: "f25", Type: "custom_emoji", Emoji: "🔥", CustomEmojiID: "25", IsAnimated: true}, packed(`{"v":"5"}`), 200},
	}
	for id, c := range cases {
		r.tg.stickers[id], r.tg.files["f"+id] = c.s, c.data
		if w := r.call("GET", "/api/emoji/file/"+id, ""); w.Code != c.status {
			t.Errorf("%s: %d, want %d", id, w.Code, c.status)
		}
	}
	r.want(t, "GET", "/api/emoji/file/404404", "", http.StatusNotFound)
	r.want(t, "GET", "/api/emoji/file/abc", "", http.StatusNotFound)
	// An animated emoji with no still picture has none to give.
	r.want(t, "GET", "/api/emoji/file/25?thumb=1", "", http.StatusNotFound)
}

func TestSearchSaysWhetherItIsOffOrLimited(t *testing.T) {
	r := newRig(t)
	r.search.err = emojilib.ErrSearchOff
	r.want(t, "GET", "/api/emoji/search", "", 409, "search_off")
	r.search.err = emojilib.ErrLimited
	r.want(t, "GET", "/api/emoji/search?q=cat", "", 429, "too_many")
	r.search.err = nil
	r.search.reply = emojiv1.SearchReply{IDs: []string{"11", "<x>", "404"}, Sets: []emojiv1.Set{{Name: "Hot", Title: "Hot", Count: 2, Cover: "11"}, {Name: "../x"}}}
	r.want(t, "GET", "/api/emoji/search?q=%F0%9F%94%A5", "", 200, `"alt":"🔥"`, `"name":"Hot"`)
	if got := r.search.asked; got[0] != "featured:" || got[1] != "sets:cat" || got[2] != "emoji:🔥" {
		t.Fatal(got)
	}
	r.on = false
	r.want(t, "GET", "/api/emoji/search", "", 403, "feature_off")
	r.want(t, "POST", "/api/emoji/sets", `{"link":"t.me/addemoji/Hot"}`, 403, "feature_off")
	r.want(t, "GET", "/api/emoji", "", 200, `"on":false`)
}

func TestSomeoneWithoutThePermissionSeesNothing(t *testing.T) {
	r := newRig(t)
	r.admin = false
	for _, path := range []string{"/api/emoji", "/api/emoji/file/11", "/api/emoji/search", "/api/emoji/set?name=Hot"} {
		r.want(t, "GET", path, "", 403)
	}
}

func TestKeepAndRemove(t *testing.T) {
	r := newRig(t)
	r.want(t, "POST", "/api/emoji/keep", `{"id":"12"}`, 200)
	r.want(t, "POST", "/api/emoji/keep", `{"id":"404"}`, 404)
	r.want(t, "DELETE", "/api/emoji/12", "", 200)
	r.want(t, "DELETE", "/api/emoji/12", "", 404)
}

func TestEveryEntityWrapsOnePlainEmojiAtItsUTF16Offset(t *testing.T) {
	text, entities := emojilib.Compose([]emojilib.Piece{
		{Text: "سلام 😀 "}, {Text: "👨‍👩‍👧", ID: "11"}, {Text: " و "}, {Text: "🇮🇷", ID: "12"}, {Text: "2️⃣", ID: "13"},
		{Text: "ab", ID: "14"}, {Text: "🔥🔥", ID: "15"}, {Text: "🔥", ID: "x"}})
	want := []string{"👨‍👩‍👧", "🇮🇷", "2️⃣"}
	if len(entities) != len(want) {
		t.Fatal(entities)
	}
	units := utf16.Encode([]rune(text))
	for i, e := range entities {
		if got := string(utf16.Decode(units[e.Offset : e.Offset+e.Length])); got != want[i] || e.Type != "custom_emoji" {
			t.Fatalf("entity %d wraps %q, want %q", i, got, want[i])
		}
	}
	if got := emojilib.HTML("11", "🔥"); got != `<tg-emoji emoji-id="11">🔥</tg-emoji>` {
		t.Fatal(got)
	}
	if got := emojilib.HTML(`1"><b>`, "🔥"); got != "🔥" {
		t.Fatal(got)
	}
}

func TestARefusedPictureNeverCostsTheMessage(t *testing.T) {
	var sent []string
	send := func(_ context.Context, body []byte) (json.RawMessage, error) {
		sent = append(sent, string(body))
		if len(sent) == 1 {
			return nil, &tg.APIError{Code: 400, Description: "Bad Request: DOCUMENT_INVALID"}
		}
		return []byte(`{}`), nil
	}
	body := `{"chat_id":-1001234567890123,"text":"<tg-emoji emoji-id=\"11\">🔥</tg-emoji> hi","reply_markup":{"inline_keyboard":[[{"text":"a","icon_custom_emoji_id":"11"}]]}}`
	if _, err := emojilib.Fallback(context.Background(), "sendMessage", []byte(body), send); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[1] != `{"chat_id":-1001234567890123,"reply_markup":{"inline_keyboard":[[{"text":"a"}]]},"text":"🔥 hi"}` {
		t.Fatal(sent)
	}
}
