package bank

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/calls"
)

// maxQuestion is the longest question, maxNews the longest piece of news an
// answer is shared for.
const (
	maxQuestion = 200
	maxNews     = 3000
)

// Standalone reports a question that means the same whoever asks it and
// whenever in a talk: it speaks of nobody, leans on nothing said before and is
// no private matter.
func Standalone(question string) bool {
	plain := Key(question)
	n := utf8.RuneCountInString(plain)
	if n > maxQuestion || len(Words(plain)) < 2 || !Impersonal(question) || !Shareable(question) {
		return false
	}
	t := data()
	if slices.ContainsFunc(t.Leading, func(p string) bool { return strings.HasPrefix(plain+" ", p) }) {
		return false
	}
	return !slices.ContainsFunc(strings.Fields(plain), func(w string) bool { return slices.Contains(t.Talk, w) })
}

// News is a forwarded or quoted text as it is compared and kept: without links,
// handles and contacts. "" is a text that may not be shared.
func News(text string) string {
	plain := linkRE.ReplaceAllString(contactRE.ReplaceAllString(stripLinks(text), " "), " ")
	plain = strings.Join(strings.Fields(plain), " ")
	n := utf8.RuneCountInString(plain)
	if n < 60 || n > maxNews || data().instruction.MatchString(calls.Normal(plain)) {
		return ""
	}
	return plain
}

func stripLinks(text string) string {
	words := strings.Fields(text)
	return strings.Join(slices.DeleteFunc(words, func(w string) bool { return linkRE.MatchString(w) }), " ")
}

// How long each kind may hold.
const (
	unknownFor  = 10 * time.Minute
	weatherFor  = time.Hour
	shortest    = 15 * time.Minute
	newsLongest = 12 * time.Hour
	factLongest = 90 * day
	factUsual   = 30 * day
)

// Reading says what an answer was made from.
type Reading struct {
	// Read is true when a page or a live source was read, Failed when a search
	// brought nothing.
	Read, Failed bool
}

// Holds bounds the model's word about how long an answer is good. ok is false
// for one that is not to be kept. asked is the dated key of the question.
func Holds(kind string, minutes int, known bool, r Reading, asked string, now time.Time) (kept string, d time.Duration, ok bool) {
	if !slices.Contains(Kinds(), kind) {
		return "", 0, false
	}
	d = time.Duration(max(minutes, 0)) * time.Minute
	switch {
	case !known || r.Failed:
		return kind, clamp(d, time.Minute, unknownFor, unknownFor), true
	case !r.Read && !stable(kind):
		return "", 0, false
	}
	switch kind {
	case KindWeather:
		return kind, weatherFor, true
	case KindNews:
		return kind, clamp(d, shortest, newsLongest, time.Hour), true
	case KindSport:
		return kind, clamp(d, 5*time.Minute, newsLongest, time.Hour), true
	case KindSchedule, KindEvent:
		return kind, clamp(d, shortest, untilDay(asked, now), untilDay(asked, now)), true
	case KindClaim:
		return kind, clamp(d, time.Hour, Expiry(KindClaim, "", false), Expiry(KindClaim, NotYet, false)), true
	}
	return kind, clamp(d, time.Hour, factLongest, factUsual), true
}

func stable(kind string) bool {
	switch kind {
	case KindFact, "person", "place", "company", "howto", "definition", "software", "product":
		return true
	}
	return false
}

func clamp(d, low, high, usual time.Duration) time.Duration {
	if d == 0 {
		d = usual
	}
	return min(max(d, low), high)
}

// untilDay is the time to the end of the day the question speaks of, a day when
// it names none.
func untilDay(asked string, now time.Time) time.Duration {
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, 1)
	for n := 2; n >= 0; n-- {
		d := now.AddDate(0, 0, n)
		if slices.Contains(strings.Fields(asked), "d"+d.Format("0102")) {
			end = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, 1)
			break
		}
	}
	return max(end.Sub(now), shortest)
}
