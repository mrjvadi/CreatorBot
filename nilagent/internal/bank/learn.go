package bank

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// entries turns a reading of pages into entries that code accepts: quoted from
// a page, shareable, and of a kind that holds.
func (b *Bank) entries(ctx context.Context, topic, lang string, pages []Page) ([]Entry, error) {
	var said struct {
		Entries []reading `json:"entries"`
	}
	if err := b.ask(ctx, learnPrompt, "Topic: "+topic+numbered(pages), &said); err != nil {
		return nil, err
	}
	now := b.Now()
	var out []Entry
	for _, r := range said.Entries[:min(len(said.Entries), 3)] {
		sources := quoted(r, pages)
		q, a := strings.TrimSpace(r.Question), strings.TrimSpace(r.Answer)
		if !learnable(r, q, a) || len(sources) == 0 {
			continue
		}
		out = append(out, Entry{Kind: r.Kind, Subject: clip(r.Subject, 100), Question: q, Key: Key(q), Lang: lang, Answer: a,
			Sources: sources, Confidence: confidence(sources), LearnedAt: now, CheckedAt: now, ExpiresAt: now.Add(Expiry(r.Kind, "", false))})
	}
	return out, nil
}

// learnable reports a reading that may be shared: a kind that holds, about no
// private person and nobody in particular.
func learnable(r reading, q, a string) bool {
	switch {
	case !slices.Contains(Kinds(), r.Kind) || r.Kind == KindClaim || r.PrivatePerson:
		return false
	case q == "" || a == "" || utf8.RuneCountInString(q) > 300 || utf8.RuneCountInString(a) > maxAnswer:
		return false
	}
	return !Live(q) && Impersonal(q) && Shareable(q, a, r.Subject)
}

// Learn keeps what the pages of an answer support. topic only says what to look
// for: nothing is taken from it. It returns how many entries were new.
func (b *Bank) Learn(ctx context.Context, topic, lang string, pages []Page) (int, error) {
	if len(pages) == 0 || Live(topic) {
		return 0, nil
	}
	list, err := b.entries(ctx, topic, lang, pages)
	if err != nil {
		if errors.Is(err, errGarbled) {
			return 0, nil
		}
		return 0, err
	}
	learned := 0
	for _, e := range list {
		old, err := b.Find(ctx, e.Question, lang, false)
		if err != nil {
			return learned, err
		}
		switch {
		case old == nil:
			learned++
		case old.Locked || old.Fresh(b.Now()):
			continue
		default:
			e = old.Update(e, b.Now())
		}
		if _, err := b.Store.SaveEntry(ctx, e); err != nil {
			return learned, fmt.Errorf("bank: %w", err)
		}
	}
	return learned, nil
}

// Refresh checks an entry again and keeps the old answer as history when it
// changed. An entry nothing can be read about stays as it is.
func (b *Bank) Refresh(ctx context.Context, e Entry) (Entry, error) {
	if e.Locked {
		return e, ErrLocked
	}
	next, err := b.reread(ctx, e)
	if err != nil {
		return e, err
	}
	// An unproven second look does not overturn what two publishers said.
	if e.Verdict != "" && e.Verdict != Unproven && next.Verdict == Unproven {
		e.ExpiresAt = b.Now().Add(Expiry(e.Kind, Unproven, false))
		if _, err := b.Store.SaveEntry(ctx, e); err != nil {
			return e, fmt.Errorf("bank: %w", err)
		}
		return e, nil
	}
	next = e.Update(next, b.Now())
	if _, err := b.Store.SaveEntry(ctx, next); err != nil {
		return e, fmt.Errorf("bank: %w", err)
	}
	return next, nil
}

// reread reads about an entry's question anew.
func (b *Bank) reread(ctx context.Context, e Entry) (Entry, error) {
	if e.Kind == KindClaim {
		next, _, err := b.verdict(ctx, e.Question, e.Lang)
		return next, err
	}
	pages, err := b.pages(ctx, e.Question)
	if err != nil {
		return Entry{}, err
	}
	list, err := b.entries(ctx, e.Question, e.Lang, pages)
	if err != nil {
		return Entry{}, err
	}
	if len(list) == 0 {
		return Entry{}, ErrNoSources
	}
	next := list[0]
	next.Kind, next.Subject = e.Kind, e.Subject
	next.ExpiresAt = b.Now().Add(Expiry(e.Kind, "", false))
	return next, nil
}
