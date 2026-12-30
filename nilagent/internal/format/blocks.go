package format

import (
	"regexp"
	"strconv"
	"strings"
)

type kind int

const (
	paragraph kind = iota
	heading
	list
	code
	table
	quote
	rule
	fold
)

type item struct {
	nested, ordered bool
	number          int
	text            string
}

// Block is one part of an answer.
type Block struct {
	kind  kind
	level int
	// title is a fold's, lang a code block's.
	title, lang string
	// lines are a paragraph's, a quote's or a code block's.
	lines    []string
	items    []item
	rows     [][]string
	children []Block
}

var (
	foldRE     = regexp.MustCompile(`^\s*:::\s*fold\b\s*(.*)$`)
	foldEndRE  = regexp.MustCompile(`^\s*:::\s*$`)
	separateRE = regexp.MustCompile(`^\s*\|[\s:|-]+\|\s*$`)
	langRE     = regexp.MustCompile(`^[a-z0-9+#-]{1,20}$`)
)

// Parse reads the model's Markdown once, with Latin digits. A fold is written
// between ":::fold Title" and ":::" on lines of their own; an unclosed one ends
// with the text, and one inside another becomes a heading of it.
func Parse(md string) []Block {
	md = Latin(strings.ReplaceAll(strings.TrimSpace(md), "\r\n", "\n"))
	p := &parser{lines: strings.Split(strings.ReplaceAll(md, "\x00", ""), "\n")}
	var out []Block
	for p.i < len(p.lines) {
		if m := foldRE.FindStringSubmatch(p.lines[p.i]); m != nil {
			p.i++
			out = append(out, Block{kind: fold, title: clean(m[1]), children: p.folded()})
			continue
		}
		if b, ok := p.next(); ok {
			out = append(out, b)
		}
	}
	return out
}

type parser struct {
	lines []string
	i     int
}

func (p *parser) folded() []Block {
	var out []Block
	for depth := 0; p.i < len(p.lines); {
		line := p.lines[p.i]
		switch m := foldRE.FindStringSubmatch(line); {
		case m != nil:
			depth++
			p.i++
			out = append(out, Block{kind: heading, level: 4, title: clean(m[1])})
		case foldEndRE.MatchString(line):
			p.i++
			if depth == 0 {
				return out
			}
			depth--
		default:
			if b, ok := p.next(); ok {
				out = append(out, b)
			}
		}
	}
	return out
}

// clean is a title without marks.
func clean(s string) string {
	return strings.TrimSpace(strings.NewReplacer("**", "", "`", "", "__", "").Replace(s))
}

// next reads the block at the cursor; false for a blank line or a stray mark.
func (p *parser) next() (Block, bool) {
	line := p.lines[p.i]
	trimmed := strings.TrimSpace(line)
	switch {
	case trimmed == "" || foldEndRE.MatchString(line):
		p.i++
		return Block{}, false
	case strings.HasPrefix(trimmed, "```"):
		return p.code(), true
	case tableRE.MatchString(line):
		return p.table(), true
	case bulletRE.MatchString(line) && !ruleRE.MatchString(line), numberRE.MatchString(line):
		return p.list(), true
	case strings.HasPrefix(trimmed, ">"):
		return p.quote(), true
	}
	p.i++
	if m := headingRE.FindStringSubmatch(line); m != nil {
		return Block{kind: heading, level: min(max(len(m[1]), 3), 4), title: clean(m[2])}, true
	}
	if ruleRE.MatchString(line) {
		return Block{kind: rule}, true
	}
	b := Block{kind: paragraph, lines: []string{line}}
	for p.i < len(p.lines) && plainLine(p.lines[p.i]) {
		b.lines = append(b.lines, p.lines[p.i])
		p.i++
	}
	return b, true
}

// plainLine is a line that belongs to the paragraph before it.
func plainLine(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "```") || strings.HasPrefix(t, ">") || strings.HasPrefix(t, ":::") {
		return false
	}
	for _, re := range []*regexp.Regexp{tableRE, bulletRE, numberRE, headingRE, ruleRE} {
		if re.MatchString(line) {
			return false
		}
	}
	return true
}

func (p *parser) code() Block {
	lang := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p.lines[p.i]), "```")))
	if !langRE.MatchString(lang) {
		lang = ""
	}
	b := Block{kind: code, lang: lang}
	for p.i++; p.i < len(p.lines) && !strings.HasPrefix(strings.TrimSpace(p.lines[p.i]), "```"); p.i++ {
		b.lines = append(b.lines, p.lines[p.i])
	}
	p.i++
	return b
}

// maxColumns is what a rich table takes.
const maxColumns = 20

func (p *parser) table() Block {
	b := Block{kind: table}
	for ; p.i < len(p.lines) && tableRE.MatchString(p.lines[p.i]); p.i++ {
		if separateRE.MatchString(p.lines[p.i]) {
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(p.lines[p.i]), "|"), "|")
		cells = cells[:min(len(cells), maxColumns)]
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		b.rows = append(b.rows, cells)
	}
	return b
}

func (p *parser) list() Block {
	b := Block{kind: list}
	for ; p.i < len(p.lines); p.i++ {
		line := p.lines[p.i]
		var it item
		var indent string
		if m := numberRE.FindStringSubmatch(line); m != nil {
			indent, it.ordered, it.text = m[1], true, m[3]
			it.number, _ = strconv.Atoi(m[2]) // digits only
		} else if m := bulletRE.FindStringSubmatch(line); m != nil && !ruleRE.MatchString(line) {
			indent, it.text = m[1], m[2]
		} else {
			break
		}
		it.nested = len(indent) >= 2 && len(b.items) > 0
		b.items = append(b.items, it)
	}
	return b
}

func (p *parser) quote() Block {
	b := Block{kind: quote}
	for ; p.i < len(p.lines); p.i++ {
		rest, ok := strings.CutPrefix(strings.TrimSpace(p.lines[p.i]), ">")
		if !ok {
			break
		}
		b.lines = append(b.lines, strings.TrimSpace(rest))
	}
	return b
}
