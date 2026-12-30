package shape

import (
	"strings"
	"unicode/utf8"
)

const (
	// Max is how much prose may be seen before the rest is put behind the
	// button, Target where it is cut.
	Max    = 420
	Target = 300
)

// Limit moves what is over the limit to More, at the end of a paragraph or, in
// one long paragraph, of a sentence. Lists, tables and code do not count and
// are never cut.
func (a Answer) Limit() Answer {
	if prose(a.Text) <= Max {
		return a
	}
	head, tail := cut(blocks(a.Text))
	if tail == "" {
		return a
	}
	a.Text = head
	a.More = strings.TrimSpace(tail + "\n\n" + a.More)
	return a
}

// blocks are the text cut at blank lines; a fenced or folded part is one.
func blocks(text string) []string {
	var out []string
	var current []string
	code, fold := false, 0
	flush := func() {
		if len(current) > 0 {
			out = append(out, strings.Join(current, "\n"))
			current = nil
		}
	}
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "```"):
			code = !code
		case code:
		case strings.HasPrefix(t, ":::fold"):
			fold++
		case t == ":::" && fold > 0:
			fold--
		case t == "" && fold == 0:
			flush()
			continue
		}
		current = append(current, l)
	}
	flush()
	return out
}

// solid is a block that is shown whole and costs nothing of the limit.
func solid(block string) bool {
	t := strings.TrimSpace(block)
	for _, mark := range []string{"```", "|", "- ", "* ", "• ", ":::fold"} {
		if strings.HasPrefix(t, mark) {
			return true
		}
	}
	digits := strings.TrimLeft(t, "0123456789")
	return len(digits) < len(t) && (strings.HasPrefix(digits, ". ") || strings.HasPrefix(digits, ") "))
}

func prose(text string) int {
	n := 0
	for _, b := range blocks(text) {
		if !solid(b) {
			n += utf8.RuneCountInString(b)
		}
	}
	return n
}

// cut keeps whole blocks while they fit; the first block is always kept, cut at
// a sentence when it alone is too long.
func cut(list []string) (head, tail string) {
	size, at := 0, 0
	for ; at < len(list); at++ {
		if !solid(list[at]) {
			n := utf8.RuneCountInString(list[at])
			if at > 0 && size+n > Target {
				break
			}
			size += n
		}
	}
	if at == 0 {
		return "", ""
	}
	head, tail = strings.Join(list[:at], "\n\n"), strings.Join(list[at:], "\n\n")
	if at == 1 && !solid(list[0]) && utf8.RuneCountInString(list[0]) > Max {
		first, rest := sentence(list[0])
		head, tail = first, strings.TrimSpace(rest+"\n\n"+tail)
	}
	return head, tail
}

// sentence cuts a paragraph after the last sentence that fits, never inside
// bold, code or a link.
func sentence(p string) (head, rest string) {
	r := []rune(p)
	best := 0
	for _, end := range sentenceEnds(r) {
		if end > Target && best > 0 {
			break
		}
		best = end
	}
	if best == 0 || best == len(r) {
		return p, ""
	}
	return strings.TrimSpace(string(r[:best])), strings.TrimSpace(string(r[best:]))
}

// marked is where a reading of a paragraph stands among its marks.
type marked struct {
	bold, code bool
	link       int
}

func (m *marked) open() bool { return m.bold || m.code || m.link > 0 }

// take reads the mark at i and reports how many more runes belong to it.
func (m *marked) take(r []rune, i int) int {
	switch r[i] {
	case '`':
		m.code = !m.code
	case '*':
		if i+1 < len(r) && r[i+1] == '*' {
			m.bold = !m.bold
			return 1
		}
	case '[', '(':
		m.link++
	case ']', ')':
		m.link--
	}
	return 0
}

// sentenceEnds are the places after a sentence, outside every mark.
func sentenceEnds(r []rune) []int {
	var out []int
	var m marked
	for i := 0; i < len(r); i++ {
		if !strings.ContainsRune(".!?؟\n", r[i]) {
			i += m.take(r, i)
			continue
		}
		// A dot inside a number or an address ends nothing.
		inside := r[i] == '.' && i+1 < len(r) && r[i+1] != ' ' && r[i+1] != '\n'
		if !m.open() && !inside {
			out = append(out, i+1)
		}
	}
	return out
}
