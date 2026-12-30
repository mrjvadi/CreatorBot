package bottext

import (
	"strings"

	"github.com/mrjvadi/products/kit/emojilib"
)

// NodeEmoji is one custom emoji: Name is its id, Text the plain emoji it wraps.
const NodeEmoji = "emoji"

const (
	emojiOpen  = `<tg-emoji emoji-id="`
	emojiClose = `</tg-emoji>`
)

// emojiTag reads a whole custom emoji at the start of s. It is one leaf: a tag
// around anything but exactly one emoji is shown as typed.
func emojiTag(s string) (Node, int) {
	rest, ok := strings.CutPrefix(s, emojiOpen)
	if !ok {
		return Node{}, 0
	}
	id, rest, ok := strings.Cut(rest[:min(len(rest), 96)], `">`)
	if !ok || !emojilib.ValidID(id) {
		return Node{}, 0
	}
	alt, _, ok := strings.Cut(rest, emojiClose)
	if !ok || !emojilib.ValidAlt(alt) {
		return Node{}, 0
	}
	return Node{Type: NodeEmoji, Name: id, Text: alt}, len(emojiOpen) + len(id) + 2 + len(alt) + len(emojiClose)
}

func emojiHTML(n *Node) string { return emojilib.HTML(n.Name, n.Text) }

// normaliseIcon checks the custom emoji before a declared button's label.
func (p *page) normaliseIcon(key string, o Override) (Override, error) {
	if _, ok := p.buttons[key]; !ok || o.Value != nil && !emojilib.ValidID(*o.Value) {
		return Override{}, problem(CodeUnknownKey, "")
	}
	return o, nil
}
