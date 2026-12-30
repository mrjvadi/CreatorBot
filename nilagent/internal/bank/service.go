package bank

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/llm"
)

// Store keeps the entries; *store.Store implements it.
type Store interface {
	Similar(ctx context.Context, key, lang string) ([]Entry, error)
	Entry(ctx context.Context, id int64) (Entry, error)
	SaveEntry(ctx context.Context, e Entry) (int64, error)
}

// Model completes a conversation.
type Model interface {
	Complete(ctx context.Context, r llm.Request) (llm.Answer, error)
}

// Researcher gathers pages about a question from independent publishers.
type Researcher interface {
	Pages(ctx context.Context, question string) ([]Page, error)
}

// Bank looks things up and checks them.
type Bank struct {
	Store    Store
	Model    Model
	Research Researcher
	// Name is the model id to call.
	Name func(context.Context) string
	Now  func() time.Time

	mu   sync.Mutex
	busy map[string]chan struct{}
}

var (
	// ErrNoSources means nothing could be read about the question.
	ErrNoSources = errors.New("bank: no page about it could be read")
	// ErrLocked means an operator fixed the entry.
	ErrLocked = errors.New("bank: the entry is locked")
)

func (b *Bank) ask(ctx context.Context, system, user string, out any) error {
	a, err := b.Model.Complete(ctx, llm.Request{Model: b.Name(ctx), Messages: []aiv1.Message{
		{Role: "system", Content: system}, {Role: "user", Content: user}}})
	if err != nil {
		return err
	}
	return decode(a.Text, out)
}

// Find is the entry that answers question, nil when the bank has none. Claims
// are only looked at when claims is true.
func (b *Bank) Find(ctx context.Context, question, lang string, claims bool) (*Entry, error) {
	key := Key(question)
	if key == "" {
		return nil, nil
	}
	got, err := b.Store.Similar(ctx, key, lang)
	if err != nil {
		return nil, fmt.Errorf("bank: %w", err)
	}
	got = slices.DeleteFunc(got, func(e Entry) bool { return !claims && e.Kind == KindClaim || !SameShape(key, e.Key) })
	for _, e := range got {
		if e.Key == key {
			return &e, nil
		}
	}
	if len(got) == 0 {
		return nil, nil
	}
	return b.Same(ctx, question, got)
}

// Same asks the model, with one tiny request holding only the question and at
// most three earlier topics, whether one of them is it; nil when none is.
func (b *Bank) Same(ctx context.Context, question string, got []Entry) (*Entry, error) {
	got = got[:min(len(got), 3)]
	var list strings.Builder
	for i, e := range got {
		fmt.Fprintf(&list, "\n%d. %s", i+1, clip(cmp.Or(e.Topic, e.Question), 300))
	}
	var said struct {
		Match int `json:"match"`
	}
	if err := b.ask(ctx, samePrompt, "Question: "+clip(question, 600)+"\nEarlier:"+list.String(), &said); err != nil {
		if errors.Is(err, errGarbled) {
			return nil, nil
		}
		return nil, err
	}
	if said.Match < 1 || said.Match > len(got) {
		return nil, nil
	}
	return &got[said.Match-1], nil
}

// one runs f for a key one at a time; who waits learns that another did it.
func (b *Bank) one(ctx context.Context, key string) (release func(), waited bool, err error) {
	for {
		b.mu.Lock()
		if b.busy == nil {
			b.busy = map[string]chan struct{}{}
		}
		running, ok := b.busy[key]
		if !ok {
			done := make(chan struct{})
			b.busy[key] = done
			b.mu.Unlock()
			return func() {
				b.mu.Lock()
				delete(b.busy, key)
				b.mu.Unlock()
				close(done)
			}, waited, nil
		}
		b.mu.Unlock()
		waited = true
		select {
		case <-running:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
}

// Check answers whether a claim holds: from the bank while it does, else by
// reading what publishers say. cached reports an answer that needed no search.
func (b *Bank) Check(ctx context.Context, claim, lang string) (e Entry, cached bool, err error) {
	var cleaned struct {
		Claim string `json:"claim"`
	}
	if err := b.ask(ctx, cleanPrompt, claim, &cleaned); err != nil && !errors.Is(err, errGarbled) {
		return Entry{}, false, err
	}
	if c := strings.TrimSpace(cleaned.Claim); c != "" && utf8.RuneCountInString(c) <= 400 {
		claim = c
	}
	release, _, err := b.one(ctx, Key(claim))
	if err != nil {
		return Entry{}, false, err
	}
	defer release()
	found, err := b.Find(ctx, claim, lang, true)
	if err != nil {
		return Entry{}, false, err
	}
	if found != nil && found.Kind == KindClaim {
		if found.Fresh(b.Now()) {
			return *found, true, nil
		}
		next, err := b.Refresh(ctx, *found)
		return next, false, err
	}
	fresh, keep, err := b.verdict(ctx, claim, lang)
	if err != nil {
		return Entry{}, false, err
	}
	if keep {
		if fresh.ID, err = b.Store.SaveEntry(ctx, fresh); err != nil {
			return Entry{}, false, fmt.Errorf("bank: %w", err)
		}
	}
	return fresh, false, nil
}

// verdict reads about a claim and judges it. keep is false for what may not be
// shared: a private person, or words that point at somebody.
func (b *Bank) verdict(ctx context.Context, claim, lang string) (Entry, bool, error) {
	pages, err := b.pages(ctx, claim)
	if err != nil {
		return Entry{}, false, err
	}
	var r reading
	if err := b.ask(ctx, verdictPrompt, "Claim: "+claim+numbered(pages), &r); err != nil {
		return Entry{}, false, err
	}
	sources := quoted(r, pages)
	v := judged(r.Verdict, sources)
	now := b.Now()
	e := Entry{Kind: KindClaim, Subject: clip(r.Subject, 100), Question: claim, Key: Key(claim), Lang: lang, Verdict: v,
		Answer: clip(strings.TrimSpace(r.Answer), maxAnswer), CorrectText: clip(strings.TrimSpace(r.CorrectText), maxAnswer),
		Sources: sources, Confidence: confidence(sources), LearnedAt: now, CheckedAt: now, ExpiresAt: now.Add(Expiry(KindClaim, v, r.Breaking))}
	if v == Unproven && r.Verdict != Unproven {
		// What was written for a verdict the pages do not carry is dropped.
		e.Answer, e.CorrectText = "", ""
	}
	keep := !r.PrivatePerson && Impersonal(claim) && Shareable(claim, e.Answer, e.CorrectText, e.Subject)
	return e, keep, nil
}

func confidence(s []Source) float64 {
	switch {
	case len(s) >= 2:
		return 0.9
	case len(s) == 1:
		return 0.6
	}
	return 0
}

func (b *Bank) pages(ctx context.Context, question string) ([]Page, error) {
	pages, err := b.Research.Pages(ctx, question)
	if err != nil {
		return nil, fmt.Errorf("bank: %w", err)
	}
	if len(pages) == 0 {
		return nil, ErrNoSources
	}
	return pages, nil
}

func numbered(pages []Page) string {
	var s strings.Builder
	for i, p := range pages {
		fmt.Fprintf(&s, "\n\n<<<PAGE %d %s %s>>>\n%s\n%s\n<<<END %d>>>", i+1, publisher(p.URL), p.Date,
			strings.ReplaceAll(p.Title, "<<<", ""), strings.ReplaceAll(clip(p.Text, 1500), "<<<", "< < <"), i+1)
	}
	return s.String()
}
