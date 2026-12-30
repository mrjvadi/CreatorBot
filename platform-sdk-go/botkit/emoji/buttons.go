package emoji

import (
	"encoding/json"
	"strings"
	"unicode"
)

type button = map[string]json.RawMessage

func str(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// isSpace also drops the direction marks a right-to-left label may carry.
func isSpace(r rune) bool { return unicode.IsSpace(r) || r == '\u200f' || r == '\u200e' }

// iconFor splits a label into the custom emoji of its first character and the
// words left.
func iconFor(marks map[rune]mark, label string, backArrow bool) (id, rest string, ok bool) {
	label = strings.TrimLeftFunc(label, isSpace)
	m, size, _, ok := at(marks, label)
	if !ok {
		return "", "", false
	}
	rest = strings.TrimFunc(label[size:], isSpace)
	if rest == "" {
		return "", "", false
	}
	if len(m.paging) > 0 {
		if backArrow {
			return "", "", false
		}
		for _, word := range m.paging {
			if strings.Contains(rest, word) {
				return "", "", false
			}
		}
	}
	return m.id, rest, true
}

// rewriteKeyboard moves the leading emoji of inline buttons into their icon.
// A reply keyboard has no inline_keyboard and is left alone: the bot matches
// the pressed text.
func rewriteKeyboard(marks map[rune]mark, markup json.RawMessage) (json.RawMessage, bool) {
	var kb map[string]json.RawMessage
	var rows [][]button
	if json.Unmarshal(markup, &kb) != nil || json.Unmarshal(kb["inline_keyboard"], &rows) != nil {
		return nil, false
	}
	backArrow := false // the keyboard pages: ◀ … ▶
	for _, row := range rows {
		for _, b := range row {
			backArrow = backArrow || strings.HasPrefix(str(b["text"]), "◀")
		}
	}
	changed := false
	for _, row := range rows {
		for _, b := range row {
			if _, has := b["icon_custom_emoji_id"]; has {
				continue
			}
			id, rest, ok := iconFor(marks, str(b["text"]), backArrow)
			if !ok {
				continue
			}
			b["text"], b["icon_custom_emoji_id"] = encode(rest), encode(id)
			changed = true
		}
	}
	if !changed {
		return nil, false
	}
	kb["inline_keyboard"] = encode(rows)
	return encode(kb), true
}

// encode marshals what was just unmarshalled, or plain strings.
func encode(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null") // unreachable: decoded JSON and strings
	}
	return raw
}
