package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/prices"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/wish"
)

const (
	// askFor is how long a wish waits for its button.
	askFor = 10 * time.Minute
	// unset stands for a time not chosen yet.
	unset = 365 * 24 * time.Hour
)

// remindersOn is the platform's switch: a group's settings switch reminders off
// for what is one person's, and a wish with a place is not that.
func (b *Bot) remindersOn(ctx context.Context) bool {
	set, err := b.c.Settings(ctx)
	return err == nil && set.Features.Reminders
}

// wished keeps a wish for later that code can read, without the model.
func (b *Bot) wished(ctx context.Context, v visit, r request) (bool, error) {
	w, ok := b.readWish(ctx, v, r)
	if !ok {
		return false, nil
	}
	code := askedLang(v, r.text)
	words := b.c.Words.Printer(code)
	rem := store.Reminder{User: v.user.ID, Chat: v.chat, Due: w.At, Daily: w.Daily, Origin: v.reply, Asker: v.user.FirstName, Lang: code}
	if err := wishContent(&rem, w, words, code); err != nil {
		return false, err
	}
	switch {
	case w.At.IsZero():
		rem.Asking, rem.Due = "time", b.c.Now().Add(unset)
	case v.group != nil && w.Place == wish.Unsaid:
		rem.Asking = "place"
	}
	id, err := b.c.Store.AddReminder(ctx, rem, b.c.Now())
	if errors.Is(err, store.ErrFull) {
		return true, b.line(ctx, v, words.T("wish.full"))
	}
	if err != nil {
		return false, err
	}
	rem.ID = id
	if err := b.settleWish(ctx, v, rem, w.Place); err != nil {
		return true, err
	}
	return true, b.record(ctx, v, r, rem.Content, "set_reminder", "code")
}

// readWish is the wish of a message's own words, when what it asks for is on.
func (b *Bot) readWish(ctx context.Context, v visit, r request) (wish.Wish, bool) {
	if !r.own || r.quoted != "" || r.document != nil || r.media != nil || !b.remindersOn(ctx) {
		return wish.Wish{}, false
	}
	w, ok := wish.Read(calls.Without(r.text, namesIn(v)), b.c.Now().In(b.c.Zone))
	noWeather := w.City != "" && (b.c.Tools.Hub == nil || !v.set.Features.Weather)
	noPrices := len(w.Items) > 0 && !v.set.Features.MarketPrice
	return w, ok && !noWeather && !noPrices
}

// wishContent writes into a reminder what the wish sends.
func wishContent(rem *store.Reminder, w wish.Wish, words lang.Printer, code string) error {
	var args map[string]any
	switch {
	case len(w.Items) > 0:
		rem.Tool, args = "market_price", map[string]any{"items": w.Items}
		rem.Content = words.T("wish.price", lang.V{"items": itemNames(words, code, w.Items)})
	case w.City != "":
		rem.Tool, args = "weather", map[string]any{"city": w.City}
		rem.Content = words.T("wish.weather", lang.V{"city": w.City})
	default:
		rem.Content = clipRunes(w.Text, 500)
		return nil
	}
	raw, err := json.Marshal(args)
	rem.Args = string(raw)
	return err
}

// settleWish asks what is still open about a stored wish with buttons, or
// confirms it. msg of the visit's own message is edited when there is one.
func (b *Bot) settleWish(ctx context.Context, v visit, rem store.Reminder, place string) error {
	switch {
	case rem.Asking == "time":
		return b.askTime(ctx, v, rem, 0)
	case rem.Asking == "place":
		return b.askPlace(ctx, v, rem, 0)
	case v.group != nil && place == wish.Private:
		return b.choosePrivate(ctx, v, rem, 0)
	}
	_, err := b.confirmWish(ctx, v, rem, "wish.here", 0)
	return err
}

func (b *Bot) wishWords(rem store.Reminder) lang.Printer { return b.c.Words.Printer(rem.Lang) }

// wishLine is one of the lines about a wish, with its time and what it sends.
func (b *Bot) wishLine(key string, rem store.Reminder) string {
	words := b.wishWords(rem)
	what := rem.Content
	if rem.Tool == "" {
		what = words.T("wish.message", lang.V{"text": clipRunes(rem.Content, 80)})
	}
	return words.T(key, lang.V{"when": b.when(words, rem), "what": what})
}

func (b *Bot) when(words lang.Printer, rem store.Reminder) string {
	at, now := rem.Due.In(b.c.Zone), b.c.Now().In(b.c.Zone)
	v := lang.V{"time": at.Format("15:04"), "date": at.Format("2006-01-02")}
	switch {
	case rem.Daily:
		return words.T("wish.daily", v)
	case at.Format("20060102") == now.Format("20060102"):
		return words.T("wish.today", v)
	case at.Format("20060102") == now.AddDate(0, 0, 1).Format("20060102"):
		return words.T("wish.tomorrow", v)
	}
	return words.T("wish.date", v)
}

func itemNames(words lang.Printer, code string, items []string) string {
	var out []string
	for _, id := range items {
		if a, ok := prices.Find(id); ok {
			out = append(out, assetName(a, code))
		}
	}
	return strings.Join(out, words.T("wish.and"))
}

// put writes a line about a wish with its buttons into msg, or as a reply.
func (b *Bot) put(ctx context.Context, v visit, msg int64, text string, markup *tg.InlineKeyboardMarkup) (int64, error) {
	return b.replace(emojiChoice(ctx, v), v, msg, escape(text), markup)
}

// cancelKeys are the button under a kept wish.
func (b *Bot) cancelKeys(ctx context.Context, v visit, rem store.Reminder) *tg.InlineKeyboardMarkup {
	return b.keys(ctx, v, "wishcancel", b.cancelKb(rem))
}

func (b *Bot) cancelKb(rem store.Reminder) *botkit.Kb {
	return botkit.NewKb().Row(botkit.Btn(iconCancel+" "+b.wishWords(rem).T("button.cancel"), "wcancel:"+itoa(rem.ID)))
}

func (b *Bot) confirmWish(ctx context.Context, v visit, rem store.Reminder, key string, msg int64) (int64, error) {
	return b.put(ctx, v, msg, b.wishLine(key, rem), b.cancelKeys(ctx, v, rem))
}

// askPlace asks where to answer: here or in private.
func (b *Bot) askPlace(ctx context.Context, v visit, rem store.Reminder, msg int64) error {
	words, key := b.wishWords(rem), itoa(rem.ID)
	kb := botkit.NewKb().Row(botkit.Btn(iconHere+" "+words.T("button.here"), "wh:"+key),
		botkit.Btn(iconPrivate+" "+words.T("button.private"), "wp:"+key))
	return b.asking(ctx, v, rem, msg, b.wishLine("wish.where", rem), b.keys(ctx, v, "wishplace", kb))
}

// askTime asks when, for a wish that only said "later".
func (b *Bot) askTime(ctx context.Context, v visit, rem store.Reminder, msg int64) error {
	words, key := b.wishWords(rem), "wt:"+itoa(rem.ID)+":"
	kb := botkit.NewKb().Row(botkit.Btn(words.T("button.half"), key+"30"), botkit.Btn(words.T("button.hour"), key+"60")).
		Row(botkit.Btn(words.T("button.morning"), key+"am"))
	return b.asking(ctx, v, rem, msg, words.T("wish.when"), b.keys(ctx, v, "wishtime", kb))
}

func (b *Bot) asking(ctx context.Context, v visit, rem store.Reminder, msg int64, text string, kb *tg.InlineKeyboardMarkup) error {
	sent, err := b.put(ctx, v, msg, text, kb)
	if err != nil {
		return err
	}
	until := b.c.Now().Add(askFor)
	if rem.Due.Before(until) {
		until = rem.Due
	}
	return b.c.Store.Asked(ctx, rem.ID, sent, until)
}

// choosePrivate moves a wish to the person's own chat. Somebody who never
// started the bot is told how; the wish stays where it is until then.
func (b *Bot) choosePrivate(ctx context.Context, v visit, rem store.Reminder, msg int64) error {
	own := rem
	own.Chat, own.Asking, own.Origin = rem.User, "", 0
	_, err := b.send(emojiChoice(ctx, v), rem.User, escape(b.wishLine("wish.private", own)), b.cancelKeys(ctx, v, own))
	if err == nil {
		if err := b.c.Store.SetReminder(ctx, own); err != nil {
			return err
		}
		_, err = b.put(ctx, v, msg, b.wishWords(rem).T("wish.sent.private"), nil)
		return err
	}
	b.c.Log.Info("private chat not open", "err", err)
	rem.Asking = ""
	if err := b.c.Store.SetReminder(ctx, rem); err != nil {
		return err
	}
	link := "https://t.me/" + b.identity().Username + "?start=w" + itoa(rem.ID)
	kb := botkit.NewKb().Row(tg.InlineKeyboardButton{Text: b.wishWords(rem).T("button.start"), URL: link})
	_, err = b.put(ctx, v, msg, b.wishWords(rem).T("wish.start"), b.keys(ctx, v, "wishstart", kb))
	return err
}

// started confirms in private a wish whose person has now opened the bot.
func (b *Bot) started(ctx context.Context, v visit, payload string) (bool, error) {
	rest, ok := strings.CutPrefix(payload, "w")
	id, err := strconv.ParseInt(rest, 10, 64)
	if !ok || err != nil || !v.private {
		return false, nil //nolint:nilerr // another payload of /start
	}
	rem, err := b.c.Store.Reminder(ctx, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && rem.User != v.user.ID {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	rem.Chat, rem.Asking = v.chat, ""
	if err := b.c.Store.SetReminder(ctx, rem); err != nil {
		return true, err
	}
	_, err = b.confirmWish(ctx, v, rem, "wish.private", 0)
	return true, err
}
