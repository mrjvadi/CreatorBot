package botbuttons

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/bottext"
	"github.com/mrjvadi/products/kit/lang"
)

// Options are the parts of an Applier that may be left out.
type Options struct {
	Log *slog.Logger
	// Catalogue has the labels and titles named by Msg; nil: the kit's.
	Catalogue *lang.Bundle
	// Language is the language of one update; nil: Persian.
	Language func(context.Context) string
	// OwnButtons is the switch of the operator's own buttons; nil: on.
	OwnButtons func(context.Context) bool
}

// Applier puts what an operator arranged on the keyboards a bot builds.
type Applier struct {
	set   Set
	book  *bottext.Book
	store *remote
	lang  func(context.Context) string
	log   *slog.Logger
	// Observe, for tests, is told every keyboard: its screen and the declared
	// key of each button, "" for one that is not declared.
	Observe func(screen string, keys []string, buttons []tg.InlineKeyboardButton)
}

// New builds the applier of set. arrangement is asked at every keyboard and may
// answer nil. A declaration bottext refuses is a build mistake.
func New(set Set, arrangement func() *pbotv1.Arrangement, o Options) (*Applier, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	store := &remote{source: arrangement, log: o.Log}
	book, err := bottext.New(set.Registry(), store, bottext.Options{Log: o.Log, Catalogue: o.Catalogue,
		Language: o.Language, OwnButtons: o.OwnButtons})
	if err != nil {
		return nil, err
	}
	return &Applier{set: set, book: book, store: store, lang: o.Language, log: o.Log}, nil
}

// Declaration is what the editor's service needs to know of the bot.
func (a *Applier) Declaration() []byte { return a.set.Marshal() }

// remote is the arrangement the bot was last told, as a bottext store.
type remote struct {
	source func() *pbotv1.Arrangement
	log    *slog.Logger

	mu   sync.Mutex
	seen *pbotv1.Arrangement
}

// changed reports a new arrangement since the last call, once.
func (r *remote) changed() bool {
	var now *pbotv1.Arrangement
	if r.source != nil {
		now = r.source()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if now == r.seen {
		return false
	}
	r.seen = now
	return true
}

// Snapshot converts an arrangement to bottext's form.
func Snapshot(a *pbotv1.Arrangement) bottext.Snapshot {
	s := bottext.Snapshot{Overrides: map[string]bottext.Override{}}
	if a == nil {
		return s
	}
	s.Version = a.Version
	for k, o := range a.Overrides {
		s.Overrides[k] = bottext.Override{Value: o.Value, Hidden: o.Hidden}
	}
	return s
}

// Load implements bottext.Store.
func (r *remote) Load(context.Context) (bottext.Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Snapshot(r.seen), nil
}

var errReadOnly = errors.New("botbuttons: the arrangement is changed in the panel")

// Save implements bottext.Store; a bot changes nothing.
func (r *remote) Save(context.Context, int64, int64, map[string]bottext.Override) (bottext.Snapshot, error) {
	return bottext.Snapshot{}, errReadOnly
}

// History implements bottext.Store.
func (r *remote) History(context.Context, string) ([]bottext.Revision, error) { return nil, nil }

// RecordFailure implements bottext.Store; the Book has already logged it.
func (r *remote) RecordFailure(context.Context, string, string) error { return nil }

// Failures implements bottext.Store.
func (r *remote) Failures(context.Context) (map[string]bottext.Failure, error) { return nil, nil }

func (a *Applier) sync() {
	if a.store.changed() {
		a.book.Forget()
	}
}

// Arrange is botkit.Sender.Arrange. A keyboard of no declared screen, and one
// the arrangement would leave empty, goes out as it was built.
func (a *Applier) Arrange(ctx context.Context, screen string, rows [][]tg.InlineKeyboardButton) [][]tg.InlineKeyboardButton {
	if a == nil {
		return rows
	}
	a.sync()
	declared, ok := a.set.Screen(screen)
	k := bottext.NewKeyboard(screen)
	var keys []string
	var flat []tg.InlineKeyboardButton
	label := a.declaredLabel(ctx, screen)
	for _, row := range rows {
		slots := make([]bottext.Slot, 0, len(row))
		for _, built := range row {
			slot := bottext.Slot{Button: built}
			if btn, values, found := identify(declared, built, label); found {
				slot.Key = btn.Key
				slot.Button = a.relabel(ctx, btn, values, built)
			}
			keys, flat = append(keys, slot.Key), append(flat, built)
			slots = append(slots, slot)
		}
		k.Row(slots...)
	}
	if a.Observe != nil {
		a.Observe(screen, keys, flat)
	}
	if !ok {
		return rows
	}
	out := a.book.Markup(ctx, k)
	if out == nil {
		return rows
	}
	a.ownTargets(ctx, out)
	return out.InlineKeyboard
}

// named are the placeholders of a catalogue label ("{value}"); they stand for a
// Value like the declared "{}".
var named = regexp.MustCompile(`\{[a-z_]+\}`)

// marked starts the label of the choice in force; an operator's label keeps it.
const marked = "✅ "

// declaredLabel is the label the bot builds a declared button with.
func (a *Applier) declaredLabel(ctx context.Context, screen string) func(Button) string {
	return func(b Button) string {
		if b.Msg == "" {
			return b.Label
		}
		for _, row := range a.book.Declared(ctx, screen) {
			for _, d := range row {
				if d.Key == b.Key {
					return named.ReplaceAllString(d.Default, Value)
				}
			}
		}
		return b.Label
	}
}

// relabel is built with the operator's label; an empty text means hidden.
func (a *Applier) relabel(ctx context.Context, btn Button, values []string, built tg.InlineKeyboardButton) tg.InlineKeyboardButton {
	label, visible := a.book.Label(ctx, btn.Key)
	if !visible {
		built.Text = ""
		return built
	}
	if a.book.Custom(ctx, btn.Key) {
		text := compose(named.ReplaceAllString(label, Value), values)
		if strings.HasPrefix(bare(built.Text), marked) && !strings.HasPrefix(bare(text), marked) {
			text = marked + text
		}
		built.Text = fa.KeepOrder(text)
	}
	return built
}

// ownTargets turns an own button that opens a screen into that screen's own
// callback, so it goes through the bot's router, its switches and its join wall
// like any other press.
func (a *Applier) ownTargets(ctx context.Context, m *tg.InlineKeyboardMarkup) {
	for _, row := range m.InlineKeyboard {
		for i, b := range row {
			if !strings.HasPrefix(b.CallbackData, bottext.CallbackPrefix) {
				continue
			}
			if act, ok := a.book.Own(ctx, b.CallbackData); ok && act.Kind == bottext.OwnScreen {
				if sc, ok := a.set.Screen(act.Screen); ok {
					row[i].CallbackData = sc.Target
				}
			}
		}
	}
}

// ErrNoButton: the press is of an own button that no longer says anything.
var ErrNoButton = errors.New("botbuttons: no such button")

// Press answers a press on an own button that sends the operator's message;
// data is the whole callback data. send gets it as Telegram HTML.
func (a *Applier) Press(ctx context.Context, data string, v bottext.Values, send func(html string) error) error {
	if a == nil {
		return ErrNoButton
	}
	a.sync()
	act, ok := a.book.Own(ctx, data)
	if !ok || act.Kind != bottext.OwnText {
		return ErrNoButton
	}
	err := a.book.SendOwn(ctx, act.ID, v, send)
	if errors.Is(err, bottext.ErrNoOwnText) {
		return ErrNoButton
	}
	return err
}
