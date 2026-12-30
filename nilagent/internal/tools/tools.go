// Package tools is what the model may ask the agent to do. Nothing here can
// touch the host, spend money or write to anyone but the person asking: the
// worst a page's injected words can reach is that person's own run.
package tools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/leak"
	"github.com/mrjvadi/nilagent/internal/prices"
	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/search"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/webpage"
)

// Searcher searches the web.
type Searcher interface {
	Search(ctx context.Context, query string, news bool, n int) ([]search.Result, error)
}

// Reader reads a page without running it.
type Reader interface {
	Read(ctx context.Context, url string) (webpage.Page, error)
}

// Renderer runs a page in the browser; nil when there is none.
type Renderer interface {
	Render(ctx context.Context, url string) (webpage.Page, error)
	Screenshot(ctx context.Context, url string) ([]byte, error)
}

// Keeper stores a person's memories and reminders.
type Keeper interface {
	Remember(ctx context.Context, user int64, content string, now time.Time) (int64, error)
	Memories(ctx context.Context, user int64) ([]store.Memory, error)
	ForgetMemory(ctx context.Context, user, id int64) error
	AddReminder(ctx context.Context, r store.Reminder, now time.Time) (int64, error)
	Reminders(ctx context.Context, user int64) ([]store.Reminder, error)
	CancelReminder(ctx context.Context, user, id int64) error
}

// Box holds what the tools are made of.
type Box struct {
	Search  Searcher
	Pages   Reader
	Browser Renderer
	Keep    Keeper
	// Wishes stores standing requests; nil when there is nowhere to.
	Wishes Wisher
	// Prices is nil when the data hub is not connected.
	Prices prices.Source
	// News and Claims are nil when they are not connected.
	News   NewsSource
	Claims Checker
	// Hub is the data hub's other services; nil when it is not connected.
	Hub Hub
	// Links are the person's public links; nil without a CDN.
	Links Links
	// Fetch is true when files can be brought into the chat.
	Fetch bool
	// Maker draws and speaks through a provider; nil when there is none.
	Maker Maker
	// Leaks refuses a call whose arguments carry one of the service's secrets.
	Leaks *leak.Filter
	Now   func() time.Time
	Zone  *time.Location
}

// Session is the tools of one run. Call is safe for concurrent use.
type Session struct {
	// wide is set once the model asked for the rest of its tools.
	wide  bool
	box   *Box
	who   Asker
	nonce string

	mu      sync.Mutex
	seen    map[string]bool
	tainted bool // text of others has entered the run
	strict  bool // tainted as it was when the current step was asked for
	opened  []Source
	found   []Source
	photos  [][]byte
	used    []string
	pending []Action
	// priceFirst offers nothing but the price tool until it answered.
	priceFirst bool
	pages      []bank.Page
	checked    *bank.Entry
	dollar     float64 // the free-market dollar, once known
	jobs       []Job
	charts     []string
	poll       *Poll
	audio      [][]byte
	kept       []requests.Request
	wishes     []int64
	// looking is what was searched, excerpts how many pages were cut for it.
	looking  string
	excerpts int
}

// Session starts the tools of one run.
func (b *Box) Session(a Asker) *Session {
	n := make([]byte, 6)
	_, _ = rand.Read(n) // never fails
	s := &Session{box: b, who: a, nonce: hex.EncodeToString(n), seen: map[string]bool{}, tainted: a.Outside}
	s.priceFirst = a.Features.MarketPrice && len(prices.Asked(a.Question)) > 0
	for _, text := range a.Said {
		s.see(text)
	}
	s.see(a.Own)
	return s
}

// BeginStep marks that the calls about to run were written by the model
// knowing only what had arrived before.
func (s *Session) BeginStep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.strict = s.tainted
}

type tool struct {
	def aiv1.Tool
	on  func(*Session) bool
	run func(*Session, context.Context, args) (string, error)
}

// args are every parameter any tool takes.
type args struct {
	Query      string   `json:"query"`
	News       bool     `json:"news"`
	URL        string   `json:"url"`
	Text       string   `json:"text"`
	When       string   `json:"when"`
	ID         int64    `json:"id"`
	Expression string   `json:"expression"`
	Offset     int      `json:"offset"`
	Daily      bool     `json:"daily"`
	Items      []string `json:"items"`
	Claim      string   `json:"claim"`

	City     string  `json:"city"`
	Days     int     `json:"days"`
	Target   string  `json:"target"`
	Word     string  `json:"word"`
	Language string  `json:"language"`
	Kind     string  `json:"kind"`
	From     string  `json:"from"`
	To       string  `json:"to"`
	Amount   float64 `json:"amount"`
	Calendar string  `json:"calendar"`
	Year     int     `json:"year"`
	Month    int     `json:"month"`
	Day      int     `json:"day"`
	Zone     string  `json:"zone"`
	Sides    int     `json:"sides"`
	Count    int     `json:"count"`
	As       string  `json:"as"`

	// Of keep_request.
	Scope     string `json:"scope"`
	On        string `json:"on"`
	Trigger   string `json:"trigger"`
	Name      string `json:"name"`
	Reaction  string `json:"reaction"`
	Direction bool   `json:"direction"`
	Length    string `json:"length"`
	Tone      string `json:"tone"`
	Emoji     string `json:"emoji"`
	Rich      *bool  `json:"rich"`
	Replaces  int64  `json:"replaces"`
}

// errText is a failure told to the model as it is.
type errText string

func (e errText) Error() string { return string(e) }

func define(name, description, params string) aiv1.Tool {
	return aiv1.Tool{Name: name, Description: description, Parameters: json.RawMessage(params)}
}

const noParams = `{"type":"object","properties":{}}`

func all() []tool {
	return slices.Concat(priceTools(), webTools(), newsTools(), claimTools(), memoryTools(), reminderTools(), otherTools(),
		hubTools(), localTools(), mediaTools(), requestTools(), moreTools())
}

// available lists the tools that are switched on for this run.
func (s *Session) available() []aiv1.Tool {
	var out []aiv1.Tool
	for _, t := range all() {
		if t.on(s) && s.offered(t.def.Name) {
			out = append(out, t.def)
		}
	}
	return out
}

func (s *Session) offered(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.priceFirst || name == priceTool
}

// Fence marks text of others that goes into the prompt as data.
func (s *Session) Fence(from, text string) string { return s.untrusted(from, text) }

// Call runs one tool call and returns what the model reads. It never fails:
// a problem is an error result, so the model can do something else.
func (s *Session) Call(ctx context.Context, name, raw string) string {
	i := slices.IndexFunc(all(), func(t tool) bool { return t.def.Name == name })
	if i < 0 || !all()[i].on(s) || !s.offered(name) {
		return "error: there is no such tool, or it is switched off"
	}
	if s.box.Leaks.Leaks(raw) {
		return "error: refused"
	}
	var a args
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return "error: the arguments are not valid JSON for this tool"
		}
	}
	// Asking for tools is no work of its own.
	if name != more {
		s.mu.Lock()
		s.used = append(s.used, name)
		s.mu.Unlock()
	}
	out, err := all()[i].run(s, ctx, a)
	var told errText
	switch {
	case errors.As(err, &told):
		return "error: " + string(told)
	case err != nil:
		return "error: " + describe(err)
	}
	return out
}

// untrusted fences text that came from elsewhere and marks the run as having
// read it.
func (s *Session) untrusted(from, text string) string {
	s.mu.Lock()
	s.tainted = true
	s.mu.Unlock()
	clean := strings.ReplaceAll(text, "<<<", "< < <")
	return fmt.Sprintf("<<<DATA %s from %s>>>\n%s\n<<<END %s>>>", s.nonce, strings.ReplaceAll(from, "<<<", ""), clean, s.nonce)
}

// Sources are the pages the run opened, or else the first search hits.
func (s *Session) Sources() []Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, limit := s.opened, 5
	if len(list) == 0 {
		list, limit = s.found, 3
	}
	return slices.Clone(list[:min(len(list), limit)])
}

// Photos are the screenshots to send.
func (s *Session) Photos() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.photos
}

// Used names the tools that ran, in order.
func (s *Session) Used() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.used)
}

func private(on func(settings.Features) bool) func(*Session) bool {
	return func(s *Session) bool { return s.who.Private && on(s.who.Features) }
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
