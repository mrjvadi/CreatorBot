package agent

import (
	"unicode/utf16"

	"github.com/gotd/td/tg"
)

// maxLinksPerMessage bounds the links reported for one message so a crafted
// post cannot inflate a tool result.
const maxLinksPerMessage = 200

// Link is one link inside a message's text. Offset and Length are UTF-16 code
// units, exactly as Telegram sends them; Text is the linked substring so a
// caller never needs offset maths.
type Link struct {
	Text   string `json:"text"`
	URL    string `json:"url"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

// convertLinks lists the text links and plain urls of a message, in text order.
func convertLinks(text string, ents []tg.MessageEntityClass) []Link {
	var units []uint16
	var out []Link
	slice := func(off, n int) (string, bool) {
		if units == nil {
			units = utf16.Encode([]rune(text))
		}
		if off < 0 || n <= 0 || off+n > len(units) {
			return "", false
		}
		return string(utf16.Decode(units[off : off+n])), true
	}
	for _, e := range ents {
		if len(out) >= maxLinksPerMessage {
			break
		}
		var url string
		var off, n int
		switch v := e.(type) {
		case *tg.MessageEntityTextURL:
			url, off, n = v.URL, v.Offset, v.Length
		case *tg.MessageEntityURL:
			off, n = v.Offset, v.Length
		default:
			continue
		}
		sub, ok := slice(off, n)
		if !ok {
			continue
		}
		if url == "" {
			url = sub
		}
		out = append(out, Link{Text: sub, URL: url, Offset: off, Length: n})
	}
	return out
}
