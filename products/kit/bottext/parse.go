package bottext

import "strings"

// frame is an element still open.
type frame struct {
	node    Node
	written string
}

type parser struct {
	stack []frame // stack[0] is the root
	text  strings.Builder
}

// Parse reads an owner's text into a tree in one pass. Allowed tags become
// elements, {name} and {{service.key}} become leaves, everything else is text.
func Parse(src string) ([]Node, error) {
	if len(src) > MaxSource {
		return nil, problem(CodeTooBig, "")
	}
	src = cleanOwner(src)
	p := &parser{stack: []frame{{}}}
	for i := 0; i < len(src); {
		n, err := p.step(src[i:])
		if err != nil {
			return nil, err
		}
		i += n
	}
	p.flush()
	if len(p.stack) > 1 {
		return nil, problem(CodeUnclosed, p.top().written)
	}
	return p.stack[0].node.Children, nil
}

// step consumes the next token of s and returns its length.
func (p *parser) step(s string) (int, error) {
	switch s[0] {
	case '<':
		if n, size := emojiTag(s); size > 0 {
			return size, p.emoji(n)
		}
		if t, ok := readTag(s); ok {
			return t.size, p.tag(t)
		}
	case '{':
		if n, size := placeholder(s); size > 0 {
			p.leaf(n)
			return size, nil
		}
	case '&':
		if r, size := entity(s); size > 0 {
			p.text.WriteString(cleanOwner(string(r)))
			return size, nil
		}
	}
	// Up to the next character that could start a token.
	n := 1 + strings.IndexAny(s[1:], "<{&")
	if n == 0 {
		n = len(s)
	}
	p.text.WriteString(s[:n])
	return n, nil
}

func (p *parser) top() *frame { return &p.stack[len(p.stack)-1] }

func (p *parser) flush() {
	if p.text.Len() == 0 {
		return
	}
	n := &p.top().node
	// Two literals can meet where an empty element was dropped.
	if last := len(n.Children) - 1; last >= 0 && n.Children[last].Type == NodeText {
		n.Children[last].Text += p.text.String()
	} else {
		n.Children = append(n.Children, Node{Type: NodeText, Text: p.text.String()})
	}
	p.text.Reset()
}

func (p *parser) leaf(n Node) {
	p.flush()
	top := &p.top().node
	top.Children = append(top.Children, n)
}

// emoji adds a custom emoji, which Telegram does not allow inside code.
func (p *parser) emoji(n Node) error {
	for _, f := range p.stack[1:] {
		if f.node.Tag == TagCode || f.node.Tag == TagPre {
			return problem(CodeBadNesting, "tg-emoji")
		}
	}
	p.leaf(n)
	return nil
}

func (p *parser) tag(t tag) error {
	if t.closing {
		return p.close(t)
	}
	if len(p.stack) > MaxDepth {
		return problem(CodeTooDeep, t.written)
	}
	if !p.mayNest(t) {
		return problem(CodeBadNesting, t.written)
	}
	n := Node{Type: NodeEl, Tag: t.name, Lang: t.lang}
	if t.name == TagLink {
		host, ok := linkHost(t.href)
		if !ok {
			return problem(CodeBadLink, t.href[:min(len(t.href), 80)])
		}
		n.Href, n.Host = t.href, host
	}
	p.flush()
	p.stack = append(p.stack, frame{node: n, written: t.written})
	return nil
}

// mayNest applies Telegram's rules: nothing inside code or pre (but the
// language of a pre), and no link, code or quote inside a link.
func (p *parser) mayNest(t tag) bool {
	if t.lang != "" && p.top().node.Tag != TagPre {
		return false
	}
	for _, f := range p.stack[1:] {
		if !p.allows(f.node.Tag, t.name) {
			return false
		}
	}
	return true
}

// allows reports whether child may open somewhere inside an open parent.
func (p *parser) allows(parent, child string) bool {
	switch parent {
	case TagCode:
		return false
	case TagPre:
		// Only <pre><code class="language-…">, as the first thing in it.
		top := p.top().node
		return child == TagCode && top.Tag == TagPre && p.text.Len() == 0 && len(top.Children) == 0
	case TagLink:
		return child != TagLink && child != TagCode && child != TagPre && child != TagQuote
	case TagQuote:
		return child != TagQuote
	}
	return true
}

func (p *parser) close(t tag) error {
	if len(p.stack) == 1 || p.top().written != t.written {
		return problem(CodeUnopened, t.written)
	}
	p.flush()
	n := p.top().node
	p.stack = p.stack[:len(p.stack)-1]
	parent := &p.top().node
	// An element with nothing in it shows nothing.
	if len(n.Children) > 0 {
		parent.Children = append(parent.Children, n)
	}
	return nil
}
