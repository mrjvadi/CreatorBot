package emojilib

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"strings"
	"unicode/utf16"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// HTML is one custom emoji for parse_mode=HTML; alt alone when id or alt is
// not usable.
func HTML(id, alt string) string {
	if !ValidID(id) || !ValidAlt(alt) {
		return html.EscapeString(alt)
	}
	return `<tg-emoji emoji-id="` + id + `">` + alt + `</tg-emoji>`
}

// Piece is a run of text, or one custom emoji when ID is set (Text is then its
// plain emoji).
type Piece struct {
	Text string
	ID   string
}

// Compose builds a message text and its custom_emoji entities. Offsets and
// lengths are UTF-16 code units, as Telegram counts them, and every entity
// wraps exactly one plain emoji; a piece that does not is sent as plain text.
func Compose(pieces []Piece) (string, []tg.MessageEntity) {
	var b strings.Builder
	var out []tg.MessageEntity
	offset := 0
	for _, p := range pieces {
		length := len(utf16.Encode([]rune(p.Text)))
		if ValidID(p.ID) && ValidAlt(p.Text) {
			out = append(out, tg.MessageEntity{Type: "custom_emoji", Offset: offset, Length: length, CustomEmojiID: p.ID})
		}
		b.WriteString(p.Text)
		offset += length
	}
	return b.String(), out
}

// Fallback is a tg.Client middleware: when Telegram refuses a message that
// carries a custom emoji (a button icon the bot may not use), it is sent once
// more with the plain emoji only, so a picture never costs the message.
func Fallback(ctx context.Context, _ string, body []byte, send tg.Send) (json.RawMessage, error) {
	result, err := send(ctx, body)
	var api *tg.APIError
	if err == nil || !errors.As(err, &api) || api.Code != 400 || strings.Contains(api.Description, "not modified") {
		return result, err
	}
	plain, changed := stripEmoji(body)
	if !changed {
		return result, err
	}
	return send(ctx, plain)
}

// stripEmoji removes button icons and <tg-emoji> wrappers from a call.
func stripEmoji(body []byte) ([]byte, bool) {
	var params any
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber() // a chat id must not pass through a float
	if dec.Decode(&params) != nil {
		return nil, false
	}
	changed := false
	params = strip(params, &changed)
	if !changed {
		return nil, false
	}
	out, err := json.Marshal(params)
	return out, err == nil
}

func strip(v any, changed *bool) any {
	switch n := v.(type) {
	case map[string]any:
		if _, ok := n["icon_custom_emoji_id"]; ok {
			delete(n, "icon_custom_emoji_id")
			*changed = true
		}
		for k, x := range n {
			n[k] = strip(x, changed)
		}
	case []any:
		for i, x := range n {
			n[i] = strip(x, changed)
		}
	case string:
		if strings.Contains(n, "<tg-emoji ") {
			*changed = true
			return unwrap(n)
		}
	}
	return v
}

// unwrap drops the <tg-emoji> tags and keeps what they wrap.
func unwrap(s string) string {
	for {
		start := strings.Index(s, "<tg-emoji ")
		if start < 0 {
			return strings.ReplaceAll(s, "</tg-emoji>", "")
		}
		end := strings.IndexByte(s[start:], '>')
		if end < 0 {
			return s
		}
		s = s[:start] + s[start+end+1:]
	}
}
