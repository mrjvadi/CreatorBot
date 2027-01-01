package groupbot

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/store"
)

// press is one button being answered.
type press struct {
	q     *tg.CallbackQuery
	parts []string // the callback data after the verb
}

func (p press) arg() string {
	if len(p.parts) == 0 {
		return ""
	}
	return p.parts[0]
}

func (p press) number(i int) int64 {
	if i >= len(p.parts) {
		return 0
	}
	n, _ := strconv.ParseInt(p.parts[i], 10, 64)
	return n
}

// buttons are the verbs of callback data. The "y" ones are confirmations and
// end with the id of the person who asked.
func (b *Bot) buttons() map[string]func(context.Context, press) error {
	return map[string]func(context.Context, press) error{
		"s": b.seen, "d": b.alertDetail, "e": b.showError, "b": b.showBot,
		"m": b.askMute, "r": b.askResolve, "f": b.askForget,
		"t": b.testBot, "w": b.askRestart,
		"ym": b.mute, "yr": b.resolve, "yf": b.forget, "yw": b.restart, "x": b.cancel,
	}
}

func (b *Bot) callback(ctx context.Context, q *tg.CallbackQuery) error {
	parts := strings.Split(q.Data, ":")
	verb, rest := parts[0], parts[1:]
	// An instance id has a colon of its own.
	switch data := strings.TrimPrefix(q.Data, verb+":"); verb {
	case "b", "t", "w":
		rest = []string{data}
	case "yw":
		at := max(strings.LastIndex(data, ":"), 0)
		rest = []string{data[:at], strings.TrimPrefix(data[at:], ":")}
	}
	run := b.buttons()[verb]
	if run == nil || q.Message == nil {
		return b.Chat.Answer(ctx, q.ID, "")
	}
	// Checked again at every press: the list may have changed since the
	// buttons were drawn.
	a, err := b.access(ctx, q.From.ID, q.Message.Chat)
	if err != nil {
		return err
	}
	if !a.ok() {
		return b.Chat.Answer(ctx, q.ID, "")
	}
	p := press{q: q, parts: rest}
	if (strings.HasPrefix(verb, "y") || verb == "x") && p.number(len(rest)-1) != q.From.ID {
		return b.Chat.Answer(ctx, q.ID, b.Lang.T("confirm.other"))
	}
	err = run(ctx, p)
	b.record(ctx, q.From, q.Message.Chat.ID, "button "+verb, strings.Join(rest, ":"), err)
	if err != nil {
		_ = b.Chat.Answer(ctx, q.ID, b.Lang.T("bot.failed"))
		return err
	}
	return b.Chat.Answer(ctx, q.ID, "")
}

func (b *Bot) alert(ctx context.Context, p press) (store.Alert, error) {
	return b.Store.Alert(ctx, p.number(0))
}

func by(u tg.User) string { return "tg:" + strconv.FormatInt(u.ID, 10) }

func (b *Bot) seen(ctx context.Context, p press) error {
	if _, err := b.Store.Ack(ctx, p.number(0), by(p.q.From), b.Now()); err != nil {
		return err
	}
	return b.say(ctx, p.q.Message, b.Lang.T("ack.done"), nil)
}

func (b *Bot) alertDetail(ctx context.Context, p press) error {
	a, err := b.alert(ctx, p)
	if err != nil {
		return err
	}
	var text string
	if a.Kind == alert.KindError || a.Kind == alert.KindSpike {
		id, _ := strconv.ParseInt(a.Args["id"], 10, 64)
		text, err = b.errorDetail(ctx, id)
	} else {
		text, err = b.componentDetail(ctx, a)
	}
	if err != nil {
		return err
	}
	return b.say(ctx, p.q.Message, text, nil)
}

func (b *Bot) showError(ctx context.Context, p press) error {
	text, err := b.errorDetail(ctx, p.number(0))
	if err != nil {
		return err
	}
	return b.say(ctx, p.q.Message, text, nil)
}

// showBot lists a bot's open errors.
func (b *Bot) showBot(ctx context.Context, p press) error {
	errs, err := b.Store.ComponentErrors(ctx, "bot:"+p.arg(), maxErrors)
	if err != nil {
		return err
	}
	if len(errs) == 0 {
		return b.say(ctx, p.q.Message, b.Lang.T("errors.none"), nil)
	}
	lines := []string{b.Lang.T("errors.head", lang.V{"count": len(errs)}), b.head(ctx, p.arg())}
	kb := botkit.NewKb()
	for _, g := range errs {
		lines = append(lines, b.Lang.T("errors.line", lang.V{
			"id": int(g.ID), "source": deliver.WhereName(b.Lang, g.Source), "why": b.why(g), "count": int(g.Count), "time": b.since(g.LastAt),
		}))
		kb.Row(botkit.Btn(b.Lang.T("btn.error", lang.V{"id": int(g.ID)}), "e:"+strconv.FormatInt(g.ID, 10)))
	}
	return b.say(ctx, p.q.Message, strings.Join(lines, "\n"), kb)
}

// ask sends a question with one button that does it and one that does not,
// both bound to the person asking.
func (b *Bot) ask(ctx context.Context, to *tg.Message, asker int64, question, label, data string) error {
	me := strconv.FormatInt(asker, 10)
	kb := botkit.NewKb().Row(botkit.BtnPrimary(label, data+":"+me)).Row(botkit.Btn(b.Lang.T("btn.keep"), "x:"+me))
	return b.say(ctx, to, question, kb)
}

// done replaces a question with what happened.
func (b *Bot) done(ctx context.Context, p press, text string) error {
	return b.Chat.Edit(ctx, p.q.Message.Chat.ID, p.q.Message.MessageID, text, nil)
}

func (b *Bot) cancel(ctx context.Context, p press) error {
	return b.done(ctx, p, b.Lang.T("done.cancel"))
}

func (b *Bot) askMute(ctx context.Context, p press) error {
	hours := int(p.number(1))
	if !slices.Contains(muteHours, hours) {
		return errors.New("groupbot: no such mute length")
	}
	v := lang.V{"count": hours}
	return b.ask(ctx, p.q.Message, p.q.From.ID, b.Lang.T("ask.mute", v), b.Lang.T("btn.mute", v),
		"ym:"+p.arg()+":"+strconv.Itoa(hours))
}

func (b *Bot) mute(ctx context.Context, p press) error {
	a, err := b.alert(ctx, p)
	if err != nil {
		return err
	}
	hours := int(p.number(1))
	if !slices.Contains(muteHours, hours) {
		return errors.New("groupbot: no such mute length")
	}
	until := b.Now().Add(time.Duration(hours) * time.Hour)
	if err := b.Store.Mute(ctx, a.Key, until, b.Now()); err != nil {
		return err
	}
	return b.done(ctx, p, b.Lang.T("done.mute", lang.V{"time": b.Lang.DateTime(until)}))
}

func (b *Bot) askResolve(ctx context.Context, p press) error {
	return b.ask(ctx, p.q.Message, p.q.From.ID, b.Lang.T("ask.resolve"), b.Lang.T("btn.resolve"), "yr:"+p.arg())
}

func (b *Bot) resolve(ctx context.Context, p press) error {
	a, err := b.alert(ctx, p)
	if err != nil {
		return err
	}
	group, err := strconv.ParseInt(a.Args["id"], 10, 64)
	if err != nil {
		return err
	}
	if err := b.Store.Resolve(ctx, group, by(p.q.From), b.Now()); err != nil {
		return err
	}
	return b.done(ctx, p, b.Lang.T("done.resolve"))
}
