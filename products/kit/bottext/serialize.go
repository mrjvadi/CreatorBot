package bottext

import "strings"

// HTML is the Telegram HTML of a filled tree. Every leaf is escaped.
func HTML(nodes []Node) string {
	var b strings.Builder
	writeHTML(&b, nodes)
	return b.String()
}

func writeHTML(b *strings.Builder, nodes []Node) {
	for i := range nodes {
		n := &nodes[i]
		if n.Type == NodeEmoji {
			b.WriteString(emojiHTML(n))
			continue
		}
		if n.Type != NodeEl {
			b.WriteString(escape(n.Text))
			continue
		}
		open, end := elementTags(n)
		b.WriteString(open)
		writeHTML(b, n.Children)
		b.WriteString(end)
	}
}

func elementTags(n *Node) (open, end string) {
	switch n.Tag {
	case TagSpoiler:
		return "<tg-spoiler>", "</tg-spoiler>"
	case TagLink:
		return `<a href="` + escapeAttr(n.Href) + `">`, "</a>"
	case TagCode:
		if n.Lang != "" {
			return `<code class="language-` + n.Lang + `">`, "</code>"
		}
	}
	return "<" + n.Tag + ">", "</" + n.Tag + ">"
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func escapeAttr(s string) string { return strings.ReplaceAll(escape(s), `"`, "&quot;") }

// Source is the canonical form of an unfilled tree, the one that is stored.
// Parsing it gives the same tree. Only what would be read as a tag, reference
// or placeholder is escaped, so "a < b & c" stays as typed.
func Source(nodes []Node) string {
	var b strings.Builder
	writeSource(&b, nodes)
	return b.String()
}

func writeSource(b *strings.Builder, nodes []Node) {
	for i := range nodes {
		n := &nodes[i]
		switch n.Type {
		case NodeText:
			writeLiteral(b, n.Text)
		case NodeEmoji:
			b.WriteString(emojiHTML(n))
		case NodeVar:
			b.WriteString("{" + n.Name + "}")
		case NodeKey:
			b.WriteString("{{" + n.Name + "}}")
		default:
			open, end := elementTags(n)
			b.WriteString(open)
			writeSource(b, n.Children)
			b.WriteString(end)
		}
	}
}

func writeLiteral(b *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		next := byte(0)
		if i+1 < len(s) {
			next = s[i+1]
		}
		if e := escapeSource(s[i], next); e != "" {
			b.WriteString(e)
			continue
		}
		b.WriteByte(s[i])
	}
}

// escapeSource is what c must be written as when next follows it, or "".
func escapeSource(c, next byte) string {
	switch {
	case c == '<' && (next == '/' || letter(next)):
		return "&lt;"
	case c == '&' && (next == '#' || letter(next)):
		return "&amp;"
	// A brace at the end of a literal could join the placeholder after it.
	case c == '{' && (next == 0 || next == '{' || next == '.' || next == '-' || wordByte(next)):
		return "&#123;"
	}
	return ""
}

func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
