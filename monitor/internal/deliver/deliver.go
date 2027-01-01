// Package deliver keeps the chats' messages in step with the alerts: one
// message per problem, sent once and edited after that.
package deliver

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/switches"
)

// ErrGone says a message can no longer be edited, so trying again is useless.
var ErrGone = errors.New("deliver: the message is gone")

// Messenger writes to a chat.
type Messenger interface {
	Send(ctx context.Context, chat int64, html string, kb *tg.InlineKeyboardMarkup) (int64, error)
	Edit(ctx context.Context, chat, message int64, html string, kb *tg.InlineKeyboardMarkup) error
}

const (
	// perPass bounds new messages at once, so a first start over a long log
	// does not flood the chat (Telegram allows about twenty a minute).
	perPass = 10
	// lastEdit is how long after its end an alert's message is still brought
	// up to date.
	lastEdit = 24 * time.Hour
	// digestHour is when the daily summary goes out, Tehran time.
	digestHour = 9
)

// Deliverer sends and edits.
type Deliverer struct {
	Store     *store.Store
	Messenger Messenger
	Lang      lang.Printer
	// Owner always gets alerts when no chat is listed.
	Owner int64
	// Buttons draws what stands under an alert's message; nil for none.
	Buttons func(monitorv1.Alert) *tg.InlineKeyboardMarkup
	// Names says who the bots of these instances are; nil leaves the ids.
	Names func(ctx context.Context, instances []string) map[string]creator.Named
	Log   *slog.Logger
}

// buttons are drawn only while the group bot answers them.
func (d *Deliverer) buttons(ctx context.Context) (func(monitorv1.Alert) *tg.InlineKeyboardMarkup, error) {
	none := func(monitorv1.Alert) *tg.InlineKeyboardMarkup { return nil }
	stored, err := d.Store.Switches(ctx)
	if err != nil || d.Buttons == nil || !switches.Set(stored).On(switches.Bot) {
		return none, err
	}
	return d.Buttons, nil
}

func (d *Deliverer) chats(ctx context.Context) ([]int64, error) {
	people, err := d.Store.People(ctx)
	if err != nil {
		return nil, err
	}
	if len(people.Chats) == 0 && d.Owner != 0 {
		return []int64{d.Owner}, nil
	}
	return people.Chats, nil
}

// Alerts brings every chat up to date. A send that fails is tried again on
// the next pass.
func (d *Deliverer) Alerts(ctx context.Context, now time.Time) error {
	chats, err := d.chats(ctx)
	if err != nil {
		return err
	}
	alerts, err := d.Store.Deliverable(ctx, now.Add(-lastEdit))
	if err != nil {
		return err
	}
	buttons, err := d.buttons(ctx)
	if err != nil {
		return err
	}
	names := d.names(ctx, alerts)
	room := perPass
	for _, a := range alerts {
		a.Alert = Name(a.Alert, names)
		card := message{text: Render(d.Lang, a.Alert, now), kb: buttons(a.Alert)}
		for _, chat := range chats {
			if err := d.one(ctx, a, chat, card, now, &room); err != nil {
				d.Log.Warn("alert not delivered", "alert", a.ID, "err", err)
			}
		}
		d.closeToldLogin(ctx, a, chats, now)
	}
	return nil
}

// names is one read for every bot the alerts speak of.
func (d *Deliverer) names(ctx context.Context, alerts []store.Alert) map[string]creator.Named {
	if d.Names == nil {
		return nil
	}
	var ids []string
	for _, a := range alerts {
		if id := AboutBot(a.Alert); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return d.Names(ctx, ids)
}

type message struct {
	text string
	kb   *tg.InlineKeyboardMarkup
}

func (d *Deliverer) one(ctx context.Context, a store.Alert, chat int64, card message, now time.Time, room *int) error {
	text := card.text
	m, err := d.Store.Message(ctx, a.ID, chat)
	switch {
	case errors.Is(err, store.ErrNotFound):
		// A problem that is over before anyone was told, or muted, is not
		// announced.
		if !a.ResolvedAt.IsZero() || a.MutedUntil.After(now) || *room == 0 {
			return nil
		}
		*room--
		m.ID, err = d.Messenger.Send(ctx, chat, text, card.kb)
	case err != nil:
		return err
	case m.Shown == text:
		return nil
	default:
		err = d.Messenger.Edit(ctx, chat, m.ID, text, card.kb)
	}
	if err != nil && !errors.Is(err, ErrGone) {
		return err
	}
	m.Shown = text
	return d.Store.SetMessage(ctx, a.ID, chat, m)
}

// Digest sends the daily summary once, after the digest hour.
func (d *Deliverer) Digest(ctx context.Context, now time.Time) error {
	local := now.In(fa.Tehran)
	day := local.Format(time.DateOnly)
	last, err := d.Store.Note(ctx, "digest")
	if err != nil || last == day || local.Hour() < digestHour {
		return err
	}
	values, err := d.summary(ctx, now)
	if err != nil {
		return err
	}
	chats, err := d.chats(ctx)
	if err != nil {
		return err
	}
	// Recorded first: a summary lost is better than one sent every pass.
	if err := d.Store.SetNote(ctx, "digest", day); err != nil {
		return err
	}
	for _, chat := range chats {
		if _, err := d.Messenger.Send(ctx, chat, d.Lang.T("digest", values), nil); err != nil {
			d.Log.Warn("digest not sent", "chat", strconv.FormatInt(chat, 10), "err", err)
		}
	}
	return nil
}

func (d *Deliverer) summary(ctx context.Context, now time.Time) (lang.V, error) {
	components, err := d.Store.Components(ctx)
	if err != nil {
		return nil, err
	}
	open, err := d.Store.OpenAlerts(ctx)
	if err != nil {
		return nil, err
	}
	errs, fresh, err := d.Store.Counts(ctx, now.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	bots := 0
	for _, c := range components {
		if c.Kind == "bot" && c.State == "running" {
			bots++
		}
	}
	return lang.V{"bots": bots, "alerts": len(open), "errors": errs, "fresh": fresh}, nil
}

// closeToldLogin ends a successful-entry alert once every chat has its
// message: it is news, not an open problem. A failure alert stays open
// while repeats may still grow its count; the watcher closes it when quiet.
// One nobody was told stays open in the panel.
func (d *Deliverer) closeToldLogin(ctx context.Context, a store.Alert, chats []int64, now time.Time) {
	if a.Kind != "login" || !a.ResolvedAt.IsZero() || len(chats) == 0 {
		return
	}
	for _, chat := range chats {
		if _, err := d.Store.Message(ctx, a.ID, chat); err != nil {
			return
		}
	}
	if err := d.Store.CloseReported(ctx, a.ID, now); err != nil {
		d.Log.Warn("login alert not closed", "alert", a.ID, "err", err)
	}
}
