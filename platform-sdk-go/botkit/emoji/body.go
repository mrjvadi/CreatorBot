package emoji

import (
	"encoding/json"
	"strings"
)

// sends are the methods whose text, rich message, caption or buttons are
// rewritten.
func sends(method string) bool {
	switch method {
	case "sendMessage", "sendRichMessage", "editMessageText", "editMessageCaption", "editMessageReplyMarkup", "editMessageMedia",
		"sendPhoto", "sendVideo", "sendAnimation", "sendAudio", "sendDocument", "sendVoice", "sendVideoNote",
		"sendSticker", "sendMediaGroup", "copyMessage":
		return true
	}
	return false
}

// change is what was done to one call.
type change struct {
	body    []byte
	text    map[string]bool // ids wrapped into text or captions
	buttons bool
	// rich is set when the text went into a rich message, whose answer has no
	// entities to judge by.
	rich bool
}

func (c *change) empty() bool { return len(c.text) == 0 && !c.buttons }

// field rewrites an HTML string field of one object, unless its formatting is
// given as entities or in another parse mode.
func field(marks map[rune]mark, obj map[string]json.RawMessage, name, entities, mode string, c *change) {
	if _, has := obj[entities]; has || !strings.EqualFold(mode, "HTML") {
		return
	}
	out, used := rewriteHTML(marks, str(obj[name]))
	if used == nil {
		return
	}
	obj[name] = encode(out)
	for id := range used {
		c.text[id] = true
	}
}

// opaqueRich are the elements of a rich message, beyond those of an ordinary
// one, that no custom emoji may be put into.
func opaqueRich(name string) bool { return name == "tg-math" || name == "tg-math-block" }

// richHTML rewrites the html of a rich_message; its blocks and markdown forms
// are left alone.
func richHTML(marks map[rune]mark, params map[string]json.RawMessage, c *change) {
	var rich map[string]json.RawMessage
	if json.Unmarshal(params["rich_message"], &rich) != nil {
		return
	}
	out, used := rewriteHTML(marks, str(rich["html"]))
	if used == nil {
		return
	}
	rich["html"], c.rich = encode(out), true
	params["rich_message"] = encode(rich)
	for id := range used {
		c.text[id] = true
	}
}

// media handles sendMediaGroup's list and editMessageMedia's object.
func media(marks map[rune]mark, params map[string]json.RawMessage, c *change) {
	raw := params["media"]
	var list []map[string]json.RawMessage
	single := false
	if json.Unmarshal(raw, &list) != nil {
		var one map[string]json.RawMessage
		if json.Unmarshal(raw, &one) != nil {
			return // a file_id
		}
		list, single = []map[string]json.RawMessage{one}, true
	}
	before := len(c.text)
	for _, item := range list {
		field(marks, item, "caption", "caption_entities", str(item["parse_mode"]), c)
	}
	switch {
	case len(c.text) == before:
	case single:
		params["media"] = encode(list[0])
	default:
		params["media"] = encode(list)
	}
}

// rewrite applies the pack to one call's parameters; buttons only when icons
// are allowed for its chat.
func rewrite(marks map[rune]mark, params map[string]json.RawMessage, icons bool) change {
	c := change{text: map[string]bool{}}
	mode := str(params["parse_mode"])
	field(marks, params, "text", "entities", mode, &c)
	field(marks, params, "caption", "caption_entities", mode, &c)
	media(marks, params, &c)
	richHTML(marks, params, &c)
	if markup, ok := params["reply_markup"]; ok && icons {
		if out, changed := rewriteKeyboard(marks, markup); changed {
			params["reply_markup"], c.buttons = out, true
		}
	}
	if !c.empty() {
		c.body = encode(params)
	}
	return c
}
