package bottext

import "strings"

// Node types.
const (
	NodeText = "text"
	NodeVar  = "var"
	NodeKey  = "key" // a {{service.key}}
	NodeEl   = "el"
)

// Element tags, the only markup a tree can hold.
const (
	TagBold    = "b"
	TagItalic  = "i"
	TagUnder   = "u"
	TagStrike  = "s"
	TagSpoiler = "spoiler"
	TagCode    = "code"
	TagPre     = "pre"
	TagQuote   = "blockquote"
	TagLink    = "a"
)

// Node is one piece of a parsed text. The panel draws these as elements; it
// never receives markup to insert.
type Node struct {
	Type string `json:"type"`
	Tag  string `json:"tag,omitempty"`
	// Text is the literal of a text node, or the filled value of a var or key.
	Text string `json:"text,omitempty"`
	Name string `json:"name,omitempty"`
	Href string `json:"href,omitempty"`
	// Host is the real host of Href, shown beside the link.
	Host     string `json:"host,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Children []Node `json:"children,omitempty"`
}

// walk calls f for every node, parents first.
func walk(nodes []Node, f func(*Node)) {
	for i := range nodes {
		f(&nodes[i])
		walk(nodes[i].Children, f)
	}
}

// plain is what a reader sees: the text of every leaf.
func plain(nodes []Node) string {
	var b strings.Builder
	walk(nodes, func(n *Node) {
		if n.Type != NodeEl {
			b.WriteString(n.Text)
		}
	})
	return b.String()
}
