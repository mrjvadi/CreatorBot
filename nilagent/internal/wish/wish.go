// Package wish reads a wish for later out of a message, where it is said
// clearly enough for code: when, whether it repeats, and what is to be sent.
package wish

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/prices"
)

//go:embed words.json
var wordsFile []byte

type table struct {
	Ask    []string `json:"ask"`
	Remind []string `json:"remind"`
	// Say asks for the words after it, Ping only for a message.
	Say       []string          `json:"say"`
	Ping      []string          `json:"ping"`
	Questions []string          `json:"questions"`
	Vague     []string          `json:"vague"`
	Private   []string          `json:"private"`
	Here      []string          `json:"here"`
	Weather   []string          `json:"weather"`
	Cities    map[string]string `json:"cities"`

	// The wordings of a time, as they are matched.
	InTime    string         `json:"in_time"`
	AtClock   string         `json:"at_clock"`
	OnDay     string         `json:"on_day"`
	Leads     []string       `json:"leads"`
	Repeats   []string       `json:"repeats"`
	Tonight   []string       `json:"tonight"`
	Parts     map[string]int `json:"parts"`
	Night     string         `json:"night"`
	AfterNoon []string       `json:"after_noon"`
	Tomorrow  []string       `json:"tomorrow"`
	Later     []string       `json:"later"`
	Hours     []string       `json:"hours"`
	Half      []string       `json:"half"`
	Quarter   []string       `json:"quarter"`
	Amounts   map[string]int `json:"amounts"`
	And       string         `json:"and"`
}

var words = sync.OnceValue(func() table { //nolint:gochecknoglobals // the embedded file never changes
	var t table
	if err := json.Unmarshal(wordsFile, &t); err != nil {
		panic(err) // the embedded file is wrong: every test of the package fails
	}
	for _, list := range [][]string{t.Ask, t.Remind, t.Say, t.Ping, t.Questions, t.Vague, t.Private, t.Here, t.Weather} {
		for i, w := range list {
			list[i] = plain(w)
		}
	}
	for k, v := range t.Cities {
		t.Cities[plain(k)] = v
	}
	return t
})

// maxWish is the longest message code reads as a wish.
const maxWish = 160

// Where a wish asked to be answered.
const (
	Unsaid  = ""
	Here    = "here"
	Private = "private"
)

// Wish is something asked for later.
type Wish struct {
	// At is zero when the message only says "later".
	At    time.Time
	Daily bool
	// Items are prices to look up, City a weather; neither is a plain message
	// whose words are Text.
	Items []string
	City  string
	Text  string
	Place string
}

func plain(s string) string {
	s = format.Latin(calls.Normal(s))
	s = strings.NewReplacer("‌", " ", "?", " ", "؟", " ", "!", " ", "،", " ", ",", " ", ".", " ").Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(s), " ")
}

// has reports whether one of the phrases stands in the text as words.
func has(text string, phrases []string) (string, bool) {
	padded := " " + text + " "
	i := slices.IndexFunc(phrases, func(p string) bool { return strings.Contains(padded, " "+p+" ") })
	if i < 0 {
		return "", false
	}
	return phrases[i], true
}

// Read is the wish in a message; ok is false when it is none, or one only the
// model can read.
func Read(message string, now time.Time) (Wish, bool) {
	text := plain(message)
	if text == "" || len([]rune(text)) > maxWish {
		return Wish{}, false
	}
	t := words()
	if _, asks := has(text, t.Ask); !asks {
		return Wish{}, false
	}
	var w Wish
	at, rest, daily, timed := when(text, now)
	if !timed {
		if _, vague := has(text, t.Vague); !vague {
			return Wish{}, false
		}
		rest = text
	}
	w.At, w.Daily = at, daily
	switch {
	case place(text, t.Private):
		w.Place = Private
	case place(text, t.Here):
		w.Place = Here
	}
	return w, what(&w, text, rest)
}

func place(text string, list []string) bool {
	_, ok := has(text, list)
	return ok
}

// what decides what is to be sent: prices, a weather, or words to say back.
func what(w *Wish, text, rest string) bool {
	t := words()
	items := prices.Asked(rest)
	if _, remind := has(rest, t.Remind); items == nil && !remind {
		items = prices.Named(rest)
	}
	if len(items) > 0 && len(items) <= 8 {
		w.Items = items
		return true
	}
	if _, weather := has(rest, t.Weather); weather {
		for _, f := range strings.Fields(rest) {
			if city, ok := t.Cities[f]; ok {
				w.City = city
				return true
			}
		}
		return false
	}
	said, ok := toSay(rest)
	if !ok {
		return false
	}
	w.Text = said
	for _, lead := range words().Leads {
		w.Text = strings.TrimPrefix(w.Text, lead)
	}
	if w.Text == "" {
		w.Text = text
	}
	return true
}

// toSay is what a message wants said back: the words after "remind me" or "tell
// me that", or nothing for a bare "message me". A question is the model's.
func toSay(rest string) (string, bool) {
	t := words()
	without := func(phrase string) string {
		return strings.TrimSpace(strings.Replace(" "+rest+" ", " "+phrase+" ", " ", 1))
	}
	if phrase, ok := has(rest, t.Remind); ok {
		return without(phrase), true
	}
	if phrase, ok := has(rest, t.Say); ok {
		_, question := has(rest, t.Questions)
		return without(phrase), !question
	}
	phrase, ok := has(rest, t.Ping)
	return "", ok && without(phrase) == ""
}

// Timed reports a message that asks for something at a time it says, whether or
// not code can read what.
func Timed(message string, now time.Time) bool {
	text := plain(message)
	_, asks := has(text, words().Ask)
	_, _, _, timed := when(text, now)
	return asks && timed
}

type timeForms struct{ in, at, day *regexp.Regexp }

var forms = sync.OnceValue(func() timeForms { //nolint:gochecknoglobals // read once from the embedded file
	t := words()
	return timeForms{regexp.MustCompile(t.InTime), regexp.MustCompile(t.AtClock), regexp.MustCompile(t.OnDay)}
})

// when finds the time said, and returns the text without it.
func when(text string, now time.Time) (at time.Time, rest string, daily, ok bool) {
	padded := text + " "
	day := forms().day.FindStringSubmatch(padded)
	clock := forms().at.FindStringSubmatch(padded)
	if m := forms().in.FindStringSubmatch(padded); m != nil && clock == nil {
		d, ok := span(m[1], m[2])
		// "in an hour" without "later" or "in" is not a time.
		if !ok || !strings.HasPrefix(strings.TrimSpace(m[0]), "in ") && !later(m[0]) {
			return time.Time{}, text, false, false
		}
		return now.Add(d), cut(padded, m[0]), false, true
	}
	if clock == nil && (day == nil || day[2] == "") {
		return time.Time{}, text, false, false
	}
	return onTheClock(text, day, clock, now)
}

// onTheClock reads an hour of a day: clock, day or both were said.
func onTheClock(text string, day, clock []string, now time.Time) (at time.Time, rest string, daily, ok bool) {
	part, rest := "", text+" "
	if day != nil {
		part = strings.TrimSpace(day[2])
		daily = slices.ContainsFunc(words().Repeats, func(p string) bool { return strings.HasPrefix(day[1], p) })
		rest = cut(rest, day[0])
	}
	hour, minute := partHour(part), 0
	if clock != nil {
		hour, _ = strconv.Atoi(clock[1])
		minute, _ = strconv.Atoi(clock[2])
		part = cmpOr(clock[3], part, dayPart(day))
		rest = cut(rest, strings.TrimSpace(clock[0]))
	}
	if hour > 23 || minute > 59 {
		return time.Time{}, text, false, false
	}
	return clockTime(now, hour, minute, part, day, clock != nil), strings.TrimSpace(rest), daily, true
}

func cmpOr(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

func dayPart(day []string) string {
	if day != nil && slices.Contains(words().Tonight, day[1]) {
		return words().Night
	}
	return ""
}

// defaultHour is the hour of a day said without one.
const defaultHour = 9

func partHour(part string) int {
	if hour, ok := words().Parts[part]; ok {
		return hour
	}
	return defaultHour
}

// clockTime is the next time the clock shows that hour, on the day said.
func clockTime(now time.Time, hour, minute int, part string, day []string, said bool) time.Time {
	if said && hour < 12 && slices.Contains(words().AfterNoon, part) {
		hour += 12
	}
	add := 0
	if day != nil && slices.Contains(words().Tomorrow, day[1]) {
		add = 1
	}
	at := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location()).AddDate(0, 0, add)
	if !at.After(now) {
		// "at 9" said at 10 in the morning is this evening, else tomorrow.
		if said && part == "" && hour < 12 && at.Add(12*time.Hour).After(now) && day == nil {
			return at.Add(12 * time.Hour)
		}
		at = at.AddDate(0, 0, 1)
	}
	return at
}

func later(m string) bool {
	return slices.ContainsFunc(words().Later, func(w string) bool { return strings.Contains(m, w) })
}

func cut(text, part string) string {
	return strings.Join(strings.Fields(strings.Replace(text, strings.TrimSpace(part), " ", 1)), " ")
}

func span(amount, unit string) (time.Duration, bool) {
	t := words()
	base := time.Minute
	if slices.Contains(t.Hours, unit) {
		base = time.Hour
	}
	switch {
	case slices.Contains(t.Half, amount):
		return base / 2, true
	// A quarter is only of an hour.
	case slices.Contains(t.Quarter, amount):
		return 15 * time.Minute, base == time.Hour
	}
	if n := spelled(amount); n > 0 {
		return time.Duration(n) * base, true
	}
	n, err := strconv.Atoi(amount)
	d := time.Duration(n) * base
	return d, err == nil && n > 0 && d <= 30*24*time.Hour
}

// spelled is a number written in words ("twenty and five"), 0 when
// it is none.
func spelled(amount string) int {
	total := 0
	for _, part := range strings.Split(amount, words().And) {
		n, ok := words().Amounts[part]
		if !ok {
			return 0
		}
		total += n
	}
	return total
}
