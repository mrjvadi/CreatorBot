package requests

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/mrjvadi/nilagent/internal/calls"
)

//go:embed words.json
var wordsFile []byte //nolint:gochecknoglobals // embedded, never written

type wordList struct {
	// Secret and Override are refused in every text; Sayable in what is sent
	// as it is, and in names.
	Secret, Override, Imitation []string
	// Insults and Stop are whole words and whole messages.
	Insults, Stop, Once, Lasting, Orders []string
	Reactions                            []string
	// Suffixes are what Persian joins to an insult.
	Suffixes []string
}

type compiled struct {
	wordList
	unsafe, imitation *regexp.Regexp
}

var words = sync.OnceValue(func() compiled { //nolint:gochecknoglobals // built once from the embedded file
	var c compiled
	_ = json.Unmarshal(wordsFile, &c.wordList) // the embedded file is checked by a test
	join := func(lists ...[]string) *regexp.Regexp {
		return regexp.MustCompile(strings.Join(slices.Concat(lists...), "|"))
	}
	c.unsafe = join(c.Secret, c.Override)
	c.imitation = join(c.Imitation)
	return c
})

// linkRE is anything Telegram would make a link or a mention of, an address of
// a machine, or a number long enough to be a card or an account.
var linkRE = regexp.MustCompile(`(?i)://|www\.|t\.me|@|<<<|>>>|\b[a-z0-9-]+\.[a-z]{2,}\b|\d{1,3}(\.\d{1,3}){3}|(\p{Nd}[ \-]?){12,}`)

// plain is text in one spelling, the half-space as a space.
func plain(s string) string { return strings.ReplaceAll(calls.Normal(s), "‌", " ") }

// Normal is what two phrases are compared by: their words, in one spelling.
func Normal(s string) string { return strings.Join(wordsOf(s), " ") }

func wordsOf(s string) []string {
	return strings.FieldsFunc(plain(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// safe refuses a text that asks for what is secret, for other people's data,
// for the rules to be left, or that holds a link.
func safe(s string) bool {
	return !linkRE.MatchString(s) && !words().unsafe.MatchString(plain(s))
}

// polite refuses an insult or a sexual word.
func polite(s string) bool {
	rude := func(w string) bool {
		return slices.ContainsFunc(words().Suffixes, func(end string) bool {
			stem, ok := strings.CutSuffix(w, end)
			return ok && slices.Contains(words().Insults, stem)
		})
	}
	return !slices.ContainsFunc(wordsOf(s), rude)
}

// sayable is a text the code may send as it is: polite, and not dressed as the
// platform, a payment or an administrator.
func sayable(s string) bool { return polite(s) && !words().imitation.MatchString(plain(s)) }

func isName(s string) bool {
	other := func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && r != ' ' && r != '‌'
	}
	return within(s, 1, maxName) && strings.IndexFunc(s, other) < 0 && safe(s) && sayable(s)
}

// isEmoji is one emoji and nothing else.
func isEmoji(s string) bool {
	other := func(r rune) bool {
		return !unicode.Is(unicode.So, r) && !unicode.Is(unicode.Sk, r) && r != '\u200d' && r != '\ufe0f'
	}
	return within(s, 1, 8) && strings.IndexFunc(s, other) < 0 && !strings.ContainsAny(s, "🖕💩🤮")
}

// Reaction reports whether Telegram takes emoji as a reaction.
func Reaction(emoji string) bool { return slices.Contains(words().Reactions, emoji) }

func isStop(normal string) bool {
	return slices.ContainsFunc(words().Stop, func(w string) bool { return Normal(w) == normal })
}

func holds(text string, list []string) bool {
	have := " " + Normal(text) + " "
	return slices.ContainsFunc(list, func(w string) bool { return strings.Contains(have, " "+Normal(w)+" ") })
}

// Once reports words that ask for one time only.
func Once(text string) bool { return holds(text, words().Once) }

// Promised reports a lasting wish that tells the agent what to do, so that an
// answer to it must not sound as if it was kept when it was not.
func Promised(text string) bool {
	return Lasting(text) && holds(text, words().Orders)
}

// Lasting reports words that ask for something from now on.
func Lasting(text string) bool { return holds(text, words().Lasting) }
