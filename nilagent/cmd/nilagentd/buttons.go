package main

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/products/kit/botbuttons"
	"github.com/mrjvadi/products/kit/bottext"
	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/bot"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

// buttonsEvery is how often the bot reads the arrangement again; a save through
// the panel is read at once.
const buttonsEvery = 30 * time.Second

// arranged is what the bot applies and what the panel edits: one arrangement in
// the agent's database.
type arranged struct {
	store *bottext.PGStore
	book  *bottext.Book
	// Applier stands where the bot builds its fixed keyboards.
	*botbuttons.Applier
	held atomic.Pointer[pbotv1.Arrangement]
	log  *slog.Logger
}

func newArranged(st *store.Store, words *lang.Bundle, current func(context.Context) (settings.Settings, error), log *slog.Logger) (*arranged, error) {
	a := &arranged{store: st.Buttons(), log: log}
	own := func(ctx context.Context) bool {
		s, err := current(ctx)
		return err == nil && s.Features.OwnButtons
	}
	set := bot.Buttons(words)
	var err error
	a.Applier, err = botbuttons.New(set, a.held.Load, botbuttons.Options{Log: log, Catalogue: words, OwnButtons: own})
	if err != nil {
		return nil, err
	}
	a.book, err = bottext.New(set.Registry(), a.store, bottext.Options{Log: log, Catalogue: words, OwnButtons: own})
	return a, err
}

// refresh reads the arrangement. A failure keeps what the bot has.
func (a *arranged) refresh(ctx context.Context) {
	snap, err := a.store.Load(ctx)
	if err != nil {
		a.log.Warn("reading the buttons", "err", err)
		return
	}
	if old := a.held.Load(); old != nil && old.Version == snap.Version {
		return
	}
	next := &pbotv1.Arrangement{Version: snap.Version, Overrides: map[string]pbotv1.ButtonOverride{}}
	for k, o := range snap.Overrides {
		next.Overrides[k] = pbotv1.ButtonOverride{Value: o.Value, Hidden: o.Hidden}
	}
	a.held.Store(next)
}

// routes mounts the editor. The API's gate has already let only a platform
// admin through.
func (a *arranged) routes(m *http.ServeMux) error {
	operator := func(r *http.Request) int64 { return panelapi.From[int64](r) }
	return a.book.Routes(m, bottext.Access{
		Can:   func(r *http.Request) bool { return operator(r) != 0 },
		Actor: operator,
		Audit: func(ctx context.Context, by int64, entries []bottext.AuditEntry) {
			for _, e := range entries {
				a.log.Info("buttons changed", "by", by, "key", e.Key)
			}
			a.refresh(ctx)
		},
	})
}
