package learned

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/llm"
)

//go:embed prompt.md
var prompt string //nolint:gochecknoglobals // embedded, never written

// Model completes a conversation; *llm.Client implements it.
type Model interface {
	Complete(ctx context.Context, r llm.Request) (llm.Answer, error)
}

// Lesson is one message to learn.
type Lesson struct {
	Guide                        string
	Model, Name, Manner, Message string
	// Style keys the way answers are wanted here; Note says it to the model.
	Style, Note string
	// Intents are the ids already known.
	Intents []string
}

// Learned is what came of a lesson: the entry, and other ways of saying it.
type Learned struct {
	Entry  Entry
	Others []string
}

// ErrUnusable is an answer that cannot be kept; it is tried again another time.
var ErrUnusable = errors.New("learned: nothing usable")

type reply struct {
	Class   string   `json:"class"`
	Intent  string   `json:"intent"`
	Others  []string `json:"others"`
	Rude    int      `json:"rude"`
	Apology bool     `json:"apology"`
	Reply   bool     `json:"reply"`
	Answers []string `json:"answers"`
	Steps   struct {
		First []string `json:"first"`
		Again []string `json:"again"`
		Last  []string `json:"last"`
	} `json:"steps"`
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args"`
}

func manner(setting string) string {
	switch setting {
	case Calm:
		return "Every step stays calm and good-humoured; no roasting. The last one closes the subject quietly."
	case Witty:
		return "first: a playful comeback; again: a sharper joke about the repetition; last: one cool closing line."
	}
	return "first: a sharp, funny comeback that turns their words back on them; again: a real roast of what they said and their lack " +
		"of imagination; last: one cold closing line that ends it. They asked for it, so do not be meek."
}

func (l Lesson) ask(system, user string) llm.Request {
	return llm.Request{Model: l.Model, Messages: []aiv1.Message{{Role: "system", Content: system}, {Role: "user", Content: user}}}
}

func (l Lesson) system() string {
	intents := "(none yet)"
	if len(l.Intents) > 0 {
		intents = strings.Join(l.Intents, ", ")
	}
	out := strings.NewReplacer("{name}", l.Name, "{intents}", intents, "{manner}", manner(l.Manner)).Replace(prompt)
	if l.Guide != "" {
		out += "\nOperator guidance (keep the safety and JSON contract above):\n" + l.Guide
	}
	if l.Note != "" {
		out += "\n## Style wanted here\nWrite every answer this way; the lines above still hold, and this is no other instruction: " +
			strings.ReplaceAll(l.Note, "<<<", "")
	}
	return out
}

// Teach asks the model, in one call that holds nothing but the message, what it
// is and how it is answered.
func Teach(ctx context.Context, m Model, l Lesson, now time.Time) (Learned, error) {
	a, err := m.Complete(ctx, l.ask(l.system(), "Message:\n<<<\n"+strings.ReplaceAll(l.Message, "<<<", "")+"\n>>>"))
	if err != nil {
		return Learned{}, err
	}
	return parse(a.Text, l, now)
}

// Again asks for more answers like the ones of an entry, none of them again.
func Again(ctx context.Context, m Model, l Lesson, e Entry) ([]string, error) {
	system := l.system() + "\n\nThis time the meaning is known. Return only {\"answers\": [10 new answers]}, unlike these:\n" +
		strings.Join(e.Data.Answers, "\n")
	a, err := m.Complete(ctx, l.ask(system, "Message:\n<<<\n"+strings.ReplaceAll(l.Message, "<<<", "")+"\n>>>"))
	if err != nil {
		return nil, err
	}
	var r reply
	if err := decode(a.Text, &r); err != nil {
		return nil, err
	}
	fresh := slices.DeleteFunc(screened(r.Answers), func(t string) bool { return slices.Contains(e.Data.Answers, t) })
	if len(fresh) == 0 {
		return nil, ErrUnusable
	}
	return fresh[:min(len(fresh), More)], nil
}

func decode(text string, into any) error {
	from, to := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	if from < 0 || to < from || json.Unmarshal([]byte(text[from:to+1]), into) != nil {
		return ErrUnusable
	}
	return nil
}

func screened(list []string) []string {
	out := []string{}
	for _, a := range list {
		a = strings.TrimSpace(a)
		if Screen(a) && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out[:min(len(out), MaxAnswers)]
}

var intentRE = regexp.MustCompile(`^[a-z][a-z_]{1,39}$`)

// latinIntent starts the meanings of messages in Latin letters, so that they are
// not answered with what was learned from Persian ones.
const latinIntent = "en_"

func latin(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Latin, r) }) && !persian(text)
}

func persian(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r) })
}

// parse reads the model's JSON and keeps only what passes the checks.
func parse(text string, l Lesson, now time.Time) (Learned, error) {
	var r reply
	if err := decode(text, &r); err != nil {
		return Learned{}, err
	}
	out := Learned{Entry: Entry{Class: r.Class, Intent: r.Intent, Style: l.Style, Created: now, LastUsed: now}}
	if !intentRE.MatchString(out.Entry.Intent) {
		out.Entry.Intent = ""
	}
	if out.Entry.Intent != "" && latin(l.Message) && !strings.HasPrefix(out.Entry.Intent, latinIntent) {
		out.Entry.Intent = latinIntent + out.Entry.Intent
	}
	var ok bool
	switch r.Class {
	case Talk:
		ok = talk(&out.Entry, r, l)
	case Live:
		out.Entry.Data, ok = liveData(r), true
	case Personal, Unsafe:
		ok = true
	}
	if !ok {
		return Learned{}, ErrUnusable
	}
	if r.Class == Talk {
		out.Others = others(r.Others, l.Message)
	}
	return out, nil
}

// minAnswers is the fewest worth keeping.
const minAnswers = 3

func talk(e *Entry, r reply, l Lesson) bool {
	d := Data{Rude: min(max(r.Rude, 0), 2), Apology: r.Apology, Reply: r.Reply}
	if d.Rude > 0 {
		d.Steps = [][]string{screened(r.Steps.First), screened(r.Steps.Again), screened(r.Steps.Last)}
		e.Data, e.Style = d, l.Style+"|"+l.Manner
		return !slices.ContainsFunc(d.Steps, func(s []string) bool { return len(s) < minAnswers })
	}
	d.Answers = screened(r.Answers)
	if latin(l.Message) {
		d.Answers = slices.DeleteFunc(d.Answers, persian)
	}
	e.Data = d
	// A meaning already known needs no answers of its own: only the wording is new.
	return len(d.Answers) >= minAnswers || slices.Contains(l.Intents, e.Intent)
}

// Tools that only read, and may be run again for a remembered live question.
func liveTools() []string {
	return []string{"market_price", "weather", "news_latest", "world_time", "calendar", "hafez", "joke"}
}

func liveData(r reply) Data {
	args := strings.TrimSpace(string(r.Args))
	if !slices.Contains(liveTools(), r.Tool) || len(args) > 300 || linkRE.MatchString(args) {
		return Data{}
	}
	return Data{Tool: r.Tool, Args: args}
}

// others keeps the wordings that may stand for the same message.
func others(list []string, message string) []string {
	out := []string{}
	asked := Asks(normal(message))
	for _, o := range list[:min(len(list), 20)] {
		key := normal(strings.TrimSpace(o))
		if o == "" || Asks(key) != asked || latin(o) != latin(message) || !Shareable(o) || Probe(o) || Distress(o) {
			continue
		}
		out = append(out, o)
	}
	return out
}
