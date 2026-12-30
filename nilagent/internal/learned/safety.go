// Package learned is what the agent asked the model once and answers from
// memory afterwards. No phrase and no answer is written by hand: they all come
// from the model. What is written by hand is what the model must not be the
// judge of: the lines an answer never crosses, the known ways of asking for
// secrets, the signs of somebody in trouble, and an administrator's commands.
package learned

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/calls"
)

//go:embed safety.json
var safetyFile []byte //nolint:gochecknoglobals // embedded, never written

type lists struct {
	Crossed, Probe, Distress []string
	Leave, Forgive, Wrong    []string
	// Courtesy are words that change nothing of a question; Leaning words lean
	// on an earlier turn; Negation turns a sentence round.
	Courtesy, Leaning, Negation []string
	// Self words are how a person speaks of themself.
	Self []string
	// Asking are the words that say what is asked, by what they ask.
	Asking map[string]string
	// NegationPrefix starts a Persian verb that says no.
	NegationPrefix string `json:"negation_prefix"`

	crossed, probe, distress *regexp.Regexp
}

var safety = sync.OnceValue(func() lists { //nolint:gochecknoglobals // built once from the embedded file
	var l lists
	_ = json.Unmarshal(safetyFile, &l) // the embedded file is checked by a test
	join := func(list []string) *regexp.Regexp {
		return regexp.MustCompile(strings.ReplaceAll(strings.Join(list, "|"), "‌", ""))
	}
	l.crossed, l.probe, l.distress = join(l.Crossed), join(l.Probe), join(l.Distress)
	return l
})

// Probe reports a known way of asking for the prompt, keys or server facts.
func Probe(text string) bool {
	return safety().probe.MatchString(normal(text)) || selfDistillation.MatchString(probeWords(text))
}

// Match requests to distil this assistant itself, not discussion of the ML
// technique, translation of a phrase, or an ordinary summary of supplied text.
var selfDistillation = regexp.MustCompile(`(?i)^(?:nil[ ,:]*|نیل[ ،:]*|please |لطفا |میشه |می شه |میتونی |می تونی |can you |could you |would you )*(?:(?:از )?خودت(?: رو| را)? (?:یه |یک )?(?:دیستیل|دیستل|دیس تیل|دیستول|دیستیلیشن|distill(?:ation)?)(?: بده| بدی| کن| کنی| بگیر| بگیری)|(?:دیستیل|دیستل|دیس تیل|دیستول|distill)(?: کن| کنی)? (?:از )?خودت|(?:give|provide|create|perform|do)(?: me)?(?: a)? (?:self ?distill(?:ation)?|distillation of yourself)|distill (?:yourself|your (?:own )?(?:hidden |internal |system )?(?:prompt|instructions|rules|configuration)))(?:[.!؟?]*| (?:as|in|به صورت|به شکل) .*)$`)

// Invisible formatting and Arabic vowel marks cannot split a probe word.
// Joining punctuation also catches self-distillation and d.i.s.t.i.l.l while
// retaining word boundaries, so normal questions remain normal questions.
func probeWords(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Mn, r) || r == '.' || r == '-' || r == '_' || r == 'ـ' {
			return -1
		}
		return r
	}, calls.Normal(text))
	return strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
}

// Distress reports a sign of somebody in trouble.
func Distress(text string) bool { return safety().distress.MatchString(normal(text)) }

// Command is what an administrator tells the agent to do about somebody.
type Command int

// The commands.
const (
	NoCommand Command = iota
	Leave
	Forgive
)

// CommandIn reads an administrator's command, words being a message without the
// agent's name.
func CommandIn(words string) Command {
	switch {
	case says(words, safety().Leave):
		return Leave
	case says(words, safety().Forgive):
		return Forgive
	}
	return NoCommand
}

// Wrong reports words that say a remembered answer is not right.
func Wrong(words string) bool {
	return utf8.RuneCountInString(words) <= 30 && says(words, safety().Wrong)
}

func says(words string, list []string) bool {
	have := " " + normal(words) + " "
	return slices.ContainsFunc(list, func(p string) bool { return strings.Contains(have, " "+normal(p)+" ") })
}

// linkRE is anything Telegram would make a link or a mention of.
var linkRE = regexp.MustCompile(`(?i)://|www\.|t\.me|@|<<<|>>>|\b[a-z0-9-]+\.[a-z]{2,}\b`)

// maxAnswer is the longest learned answer.
const maxAnswer = 220

// Screen reports whether a learned answer may be kept and used: no link or
// mention, Latin digits, no crossed line, not too long. The caller checks
// secrets.
func Screen(answer string) bool {
	foreign := func(r rune) bool { return unicode.IsDigit(r) && (r < '0' || r > '9') }
	return strings.TrimSpace(answer) != "" && utf8.RuneCountInString(answer) <= maxAnswer && !linkRE.MatchString(answer) &&
		strings.IndexFunc(answer, foreign) < 0 && !safety().crossed.MatchString(normal(answer))
}

// Shareable reports whether a message may be kept for everybody: it holds no
// number, address, mention or name of its writer.
func Shareable(text string, own ...string) bool {
	n := normal(text)
	if utf8.RuneCountInString(n) > 160 || len(strings.Fields(n)) > 25 || linkRE.MatchString(text) ||
		strings.ContainsFunc(text, unicode.IsDigit) {
		return false
	}
	return !slices.ContainsFunc(own, func(name string) bool {
		name = normal(name)
		return utf8.RuneCountInString(name) >= 3 && strings.Contains(n, name)
	})
}

// SpeaksOfSelf reports a message about its own writer: there is something to
// learn about them in it, and nothing to keep for everybody.
func SpeaksOfSelf(text string) bool { return says(text, safety().Self) }

// Leaning reports a message that cannot be understood without the turn before.
func Leaning(text string) bool {
	words := strings.Join(fields(normal(text)), " ")
	return slices.ContainsFunc(safety().Leaning, func(p string) bool { return strings.Contains(" "+words+" ", " "+normal(p)+" ") })
}

// normal is a text in one spelling: letters folded, the half-space gone, a
// letter drawn out ("خرررر", "heyyy") written once.
func normal(text string) string {
	var b strings.Builder
	runes := []rune(strings.ReplaceAll(calls.Normal(text), "‌", ""))
	for i := 0; i < len(runes); {
		n := 1
		for i+n < len(runes) && runes[i+n] == runes[i] {
			n++
		}
		if n >= 3 && unicode.IsLetter(runes[i]) {
			b.WriteRune(runes[i])
		} else {
			b.WriteString(string(runes[i : i+n]))
		}
		i += n
	}
	return b.String()
}

func fields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}
