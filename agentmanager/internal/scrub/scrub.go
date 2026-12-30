// Package scrub removes secrets and personal data from log text before it
// leaves the server. It errs towards removing: a value it cannot tell apart
// from a secret goes, even if that loses a detail an operator wanted.
package scrub

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const gone = "[redacted]"

type rule struct {
	re   *regexp.Regexp
	with string
}

// rules run in order: the ones that understand a structure first, the blunt
// ones for whatever is left.
var rules = []rule{ //nolint:gochecknoglobals // compiled once, never written
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]+-----.*`), gone},
	// A header takes the rest of the line with it: schemes and cookies have
	// no reliable end.
	{regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|cookie|set-cookie|x-[a-z-]*(?:token|key|secret|auth)[a-z-]*)\b["']?\s*[:=].*`), "${1}: " + gone},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[^\s"',]+`), "${1} " + gone},
	// Telegram links are invitations or private chats.
	{regexp.MustCompile(`(?i)\b(?:https?://)?(?:t\.me|telegram\.me|telegram\.dog)/[^\s"']+`), "[link]"},
	{regexp.MustCompile(`(?i)\btg://[^\s"']+`), "[link]"},
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*)://[^\s/"']*@[^\s"']*`), "${1}://" + gone},
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s"'?#]+)[?#][^\s"']*`), "${1}"},
	{regexp.MustCompile(`(?i)/bot[0-9]+:[A-Za-z0-9_-]+`), "/bot" + gone},
	{regexp.MustCompile(`\b[0-9]{5,}:[A-Za-z0-9_-]{20,}`), gone},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`), gone},
	{regexp.MustCompile(`\bS[UAONCPX][A-Z2-7]{40,}\b`), gone},
	{regexp.MustCompile(`(?i)([a-z_-]*(?:password|passwd|pwd|secret|token|api[_-]?key|service[_-]?key|private[_-]?key|seed|dsn|signature|hmac|credential)s?|\bkey|\bsig|\bpass)(["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&)}\]]+)`), "${1}${2}" + gone},
	{regexp.MustCompile(`[^\s"'/]+:[^\s"'/@]+@[^\s"']+`), gone},
	{regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), "[email]"},
	{regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`), "[ip]"},
	// Telegram ids, phone numbers, card numbers.
	{regexp.MustCompile(`\+?\b[0-9]{7,}\b`), "#"},
}

var (
	opaque  = regexp.MustCompile(`[A-Za-z0-9_+=-]{24,}`)                //nolint:gochecknoglobals // compiled once
	base64s = regexp.MustCompile(`[A-Za-z0-9+/]{32,}={0,2}`)            //nolint:gochecknoglobals // compiled once
	quoted  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'`) //nolint:gochecknoglobals // compiled once
)

// Scrubber redacts text. It is safe for concurrent use.
type Scrubber struct{ known []string }

// New takes values that are secrets wherever they appear.
func New(known ...string) *Scrubber {
	kept := make([]string, 0, len(known))
	for _, k := range known {
		if len(k) >= minKnown {
			kept = append(kept, k)
		}
	}
	// Longest first, so that a secret containing a shorter one goes whole.
	slices.SortFunc(kept, func(a, b string) int { return len(b) - len(a) })
	return &Scrubber{known: slices.Compact(kept)}
}

// Text returns s without secrets, at most max bytes long.
func (s *Scrubber) Text(text string, maxLen int) string {
	text = strings.ToValidUTF8(text, "")
	for _, k := range s.known {
		text = strings.ReplaceAll(text, k, gone)
	}
	for _, r := range rules {
		text = r.re.ReplaceAllString(text, r.with)
	}
	text = base64s.ReplaceAllStringFunc(text, mixedCase)
	text = opaque.ReplaceAllStringFunc(text, func(m string) string { return ifRandom(m, 3) })
	text = quoted.ReplaceAllStringFunc(text, quotedValue)
	return truncate(foreign(text), maxLen)
}

// ifRandom drops a long run that mixes letters with several digits: ids,
// hashes and keys do, words and Go names do not.
func ifRandom(m string, digits int) string {
	var d, l int
	for _, r := range m {
		switch {
		case unicode.IsDigit(r):
			d++
		case unicode.IsLetter(r):
			l++
		}
	}
	if d >= digits && l >= 1 {
		return gone
	}
	return m
}

func mixedCase(m string) string {
	if strings.ContainsFunc(m, unicode.IsUpper) && strings.ContainsFunc(m, unicode.IsLower) && strings.ContainsFunc(m, unicode.IsDigit) {
		return gone
	}
	return m
}

// quotedValue keeps a quoted identifier (a column, a subject) and drops
// anything that could be something a person typed.
func quotedValue(m string) string {
	body := m[1 : len(m)-1]
	if len(body) <= 48 && !strings.ContainsFunc(body, func(r rune) bool { return r == ' ' || r > unicode.MaxASCII }) {
		return m
	}
	return `"…"`
}

// foreign replaces every run of non-English letters: the services log in
// English, so such text is a person's name or message.
func foreign(text string) string {
	var b strings.Builder
	in := false
	for _, r := range text {
		other := isForeign(r)
		joins := in && (r == ' ' || r == '\u200c') // a space inside the run
		switch {
		case other && !in:
			b.WriteString("[…]")
		case !other && !joins:
			b.WriteRune(r)
		}
		in = other || joins
	}
	return b.String()
}

func isForeign(r rune) bool {
	return r > unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r))
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
