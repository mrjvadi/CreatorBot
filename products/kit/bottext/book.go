package bottext

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/lang"
)

// cacheTTL is how long the overrides are kept before the store is asked again.
const cacheTTL = 5 * time.Second

// Keys fills {{service.key}} placeholders; *textkeys.Client is one.
type Keys interface {
	Render(ctx context.Context, text string) string
}

// Options are the parts of a Book that may be left out.
type Options struct {
	Keys Keys             // nil: {{service.key}} stays as typed
	Log  *slog.Logger     // nil: slog.Default()
	Now  func() time.Time // nil: time.Now
	// BotName, when the product knows it, is the {bot_name} of the panel's
	// preview and the name over its demo, in place of the declared sample.
	BotName string
	// Catalogue has the texts in the other languages, and the Persian of a
	// declaration that leaves it empty; nil: the kit's.
	Catalogue *lang.Bundle
	// Language is the bot's language, asked at every message; nil: Persian.
	// lang.With on a context wins, for a user's own choice.
	Language func(context.Context) string
	// Shown says whether the bot sends a button at all now, so the panel's demo
	// leaves out one of a switched-off feature; nil: every button.
	Shown func(ctx context.Context, button string) bool
	// OwnButtons is the feature switch of owners' own buttons; nil: on.
	OwnButtons func(ctx context.Context) bool
	// Emoji says the panel may offer the custom emoji picker: the product
	// mounts kit/emojilib; nil: it does not.
	Emoji func(ctx context.Context) bool
}

// Book renders a product's texts and keyboards with the owner's changes.
type Book struct {
	*page    // the declaration in Persian, the language it is written in
	home     *page
	cat      *lang.Bundle
	language func(context.Context) string
	// offered are the languages the panel edits: Persian alone until the
	// product brings catalogues of its own, or its English page would show
	// Persian words.
	offered []lang.Lang
	pages   sync.Map // code -> *page

	store   Store
	keys    Keys
	log     *slog.Logger
	now     func() time.Time
	botName string
	visible func(context.Context, string) bool
	// ownSwitch is Options.OwnButtons.
	ownSwitch func(context.Context) bool
	// emoji is Options.Emoji.
	emoji func(context.Context) bool

	mu       sync.Mutex
	snap     Snapshot
	loadedAt time.Time
	reported map[string]time.Time
}

// New checks the declaration and returns its Book.
func New(reg Registry, store Store, o Options) (*Book, error) {
	own := o.Catalogue != nil && o.Catalogue != lang.Kit()
	if !own {
		o.Catalogue = lang.Kit()
	}
	reg = localize(reg, o.Catalogue, lang.Default)
	if err := reg.Check(); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, fmt.Errorf("bottext: a store is required")
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	b := &Book{cat: o.Catalogue, language: o.Language, store: store, keys: o.Keys, log: o.Log, now: o.Now,
		botName: o.BotName, visible: o.Shown, ownSwitch: o.OwnButtons, emoji: o.Emoji, reported: map[string]time.Time{}}
	b.home = newPage(b, lang.Default, reg)
	b.page = b.home
	b.offered = o.Catalogue.Languages()
	if !own {
		b.offered = b.offered[:1] // Persian is first
	}
	return b, nil
}

// Forget drops the cached overrides, for a change made around the Book (a
// product's own older editor).
func (b *Book) Forget() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.loadedAt = time.Time{}
}

// snapshot is the overrides in force. When the store cannot be read the last
// known ones are used: a text is never a reason for a bot to fall silent.
func (b *Book) snapshot(ctx context.Context) Snapshot {
	now := b.now()
	b.mu.Lock()
	cached, at := b.snap, b.loadedAt
	b.mu.Unlock()
	if !at.IsZero() && now.Sub(at) < cacheTTL {
		return cached
	}
	s, err := b.store.Load(ctx)
	if err != nil {
		b.log.Warn("bot texts could not be read", "err", err)
		return cached
	}
	return b.remember(s, now)
}

// remember caches s unless a newer version is already there.
func (b *Book) remember(s Snapshot, now time.Time) Snapshot {
	s.Overrides = maps.Clone(s.Overrides)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loadedAt.IsZero() || s.Version >= b.snap.Version {
		b.snap, b.loadedAt = s, now
	}
	return b.snap
}

// report records that the owner's version of key could not be used, at most
// once a minute per key.
func (b *Book) report(ctx context.Context, key, reason string) {
	now := b.now()
	b.mu.Lock()
	last, seen := b.reported[key]
	due := !seen || now.Sub(last) >= time.Minute
	if due {
		b.reported[key] = now
	}
	b.mu.Unlock()
	if !due {
		return
	}
	b.log.Warn("bot text fell back to the default", "key", key, "reason", reason)
	if err := b.store.RecordFailure(ctx, key, reason); err != nil {
		b.log.Warn("bot text failure could not be recorded", "key", key, "err", err)
	}
}

// shown are the Vars of t as the panel shows them: with the bot's own name.
func (p *page) shown(t Text) []Var {
	vars := append([]Var(nil), p.reg.vars(t)...)
	for i := range vars {
		if vars[i].Name == "bot_name" && p.book.botName != "" {
			vars[i].Sample = p.book.botName
		}
	}
	return vars
}
