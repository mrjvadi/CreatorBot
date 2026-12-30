package botcopy

import (
	"regexp"
	"slices"
	"strings"

	"github.com/mrjvadi/products/kit/bottext"
)

// ServiceKey matches a {{service.key}}.
var ServiceKey = regexp.MustCompile(`\{\{[a-z0-9_-]{1,32}(?:\.[a-z0-9_-]{1,32}){0,2}\}\}`)

var token = regexp.MustCompile(ServiceKey.String() + `|\{[a-z_]+\}`)

// PlainSource is an old plain-text template as a source: {{keys}} and the
// {words} in filled, which the message filled, stay; everything else is
// literal. adjust, when not nil, may change the text just before a kept token.
func PlainSource(v string, filled []string, adjust func(tok, before string) string) string {
	var nodes []bottext.Node
	literal := func(s string) {
		if s != "" {
			nodes = append(nodes, bottext.Node{Type: bottext.NodeText, Text: s})
		}
	}
	last := 0
	for _, m := range token.FindAllStringIndex(v, -1) {
		tok := v[m[0]:m[1]]
		var n bottext.Node
		switch {
		case strings.HasPrefix(tok, "{{"):
			n = bottext.Node{Type: bottext.NodeKey, Name: tok[2 : len(tok)-2]}
		case slices.Contains(filled, tok):
			n = bottext.Node{Type: bottext.NodeVar, Name: tok[1 : len(tok)-1]}
		default:
			continue
		}
		before := v[last:m[0]]
		if adjust != nil {
			before = adjust(tok, before)
		}
		literal(before)
		nodes = append(nodes, n)
		last = m[1]
	}
	literal(v[last:])
	return bottext.Source(nodes)
}
