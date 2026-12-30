package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

const (
	// A source that does not answer is asked again, for retryFor at most.
	retryEvery = time.Minute
	retryFor   = 10 * time.Minute
)

// mayRemind reports whether a reminder may still be sent where it is for.
func (b *Bot) mayRemind(ctx context.Context, set settings.Settings, r store.Reminder) bool {
	p, err := b.c.Store.Person(ctx, r.User)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		b.c.Log.Warn("reminder", "err", err)
		return false
	}
	who := settings.Who{Admin: b.admin(r.User), Allowed: p.Allowed, Blocked: p.Blocked}
	if r.Chat == r.User {
		return set.Access.Admits(who)
	}
	g, err := b.c.Store.Group(ctx, r.Chat, b.today())
	if err != nil {
		b.c.Log.Warn("reminder", "err", err)
		return false
	}
	return !p.Blocked && set.Answers(g.ID, g.State)
}

// remind sends one claimed reminder: its words, or what its lookup says now.
func (b *Bot) remind(ctx context.Context, set settings.Settings, r store.Reminder) {
	if !b.mayRemind(ctx, set, r) {
		return
	}
	p, err := b.c.Store.Person(ctx, r.User)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		b.c.Log.Warn("reminder", "err", err)
		return
	}
	code := r.Lang
	if code == "" {
		code = screenLang(set, p)
	}
	words := b.c.Words.Printer(code)
	planned := r.Due
	if r.Planned != nil {
		planned = *r.Planned
	}
	html, ok := b.dueHTML(ctx, words, code, r)
	if !ok {
		if b.c.Now().Sub(planned) < retryFor {
			if err := b.c.Store.Retry(ctx, r.ID, b.c.Now().Add(retryEvery)); err != nil {
				b.c.Log.Warn("reminder", "err", err)
			}
			return
		}
		html = escape(words.T("wish.failed", lang.V{"what": r.Content}))
	}
	b.sendDue(ctx, r, html, planned)
}

// dueHTML is what a due reminder says; false when its lookup failed.
func (b *Bot) dueHTML(ctx context.Context, words lang.Printer, code string, r store.Reminder) (string, bool) {
	if r.Tool == "" {
		return page.New(iconWish, words.T("reminder.due")).Text(r.Content).HTML(), true
	}
	text, ok := b.lookedUp(ctx, words, code, r)
	if !ok {
		return "", false
	}
	return format.HTML(text), true
}

func (b *Bot) sendDue(ctx context.Context, r store.Reminder, html string, planned time.Time) {
	err := b.sendWished(ctx, r, html)
	var api *tg.APIError
	switch {
	case errors.As(err, &api) && api.IsTooManyRequests():
		if err := b.c.Store.Unclaim(ctx, r.ID); err != nil {
			b.c.Log.Warn("reminder", "err", err)
		}
		return
	case err != nil:
		b.c.Log.Info("reminder not sent", "err", err)
	}
	if !r.Daily {
		return
	}
	next := planned
	for !next.After(b.c.Now()) {
		next = next.AddDate(0, 0, 1)
	}
	if err := b.c.Store.Again(ctx, r.ID, next); err != nil {
		b.c.Log.Warn("reminder", "err", err)
	}
}

// sendWished replies to the message that asked in a group; when that is gone,
// the person is named instead.
func (b *Bot) sendWished(ctx context.Context, r store.Reminder, html string) error {
	group := r.Chat != r.User
	o := tg.SendOpts{ParseMode: "HTML", NoLinkPreview: true}
	if group {
		o.ReplyTo = r.Origin
	}
	if !group || r.Origin != 0 {
		_, err := b.c.TG.SendMessageOpts(ctx, r.Chat, b.safe(html), o)
		if !group || !badRequest(err) {
			return err
		}
	}
	name := r.Asker
	if name == "" {
		name = strconv.FormatInt(r.User, 10)
	}
	_, err := b.send(ctx, r.Chat, `<a href="tg://user?id=`+strconv.FormatInt(r.User, 10)+`">`+escape(name)+"</a>\n"+html, nil)
	return err
}

// lookedUp is what a wish's lookup says now.
func (b *Bot) lookedUp(ctx context.Context, words lang.Printer, code string, r store.Reminder) (string, bool) {
	switch r.Tool {
	case "market_price":
		res, ok := b.priceAnswer(ctx, words, code, argItems(r.Args))
		return iconPrice + " " + res.Text, ok
	case "weather":
		text, err := b.weather(ctx, words, r.Args)
		if err != nil {
			b.c.Log.Info("weather", "err", err)
		}
		return text, err == nil
	}
	return "", false
}

var errNoWeather = errors.New("bot: no weather")

// weather writes the weather of a city now, from the data hub.
func (b *Bot) weather(ctx context.Context, words lang.Printer, args string) (string, error) {
	var a struct {
		City string `json:"city"`
	}
	if err := json.Unmarshal([]byte(args), &a); err != nil || b.c.Tools.Hub == nil {
		return "", errNoWeather
	}
	ctx, cancel := context.WithTimeout(ctx, quickTimeout)
	defer cancel()
	places, err := b.c.Tools.Hub.Lookup(ctx, "/v1/weather/geocode", url.Values{"name": {a.City}, "count": {"1"}, "language": {"en"}}, 24*time.Hour)
	if err != nil {
		return "", fmt.Errorf("bot: weather: %w", err)
	}
	found, _ := places["locations"].([]any)
	if len(found) == 0 {
		return "", errNoWeather
	}
	place, _ := found[0].(map[string]any)
	id, ok := place["id"].(float64)
	if !ok {
		return "", errNoWeather
	}
	got, err := b.c.Tools.Hub.Lookup(ctx, "/v1/weather/current", url.Values{"location_id": {strconv.FormatInt(int64(id), 10)}}, 10*time.Minute)
	if err != nil {
		return "", fmt.Errorf("bot: weather: %w", err)
	}
	now, _ := got["current"].(map[string]any)
	temp, ok := now["temperature"].(float64)
	if !ok {
		return "", errNoWeather
	}
	number := func(v any) string {
		n, _ := v.(float64)
		return strconv.Itoa(int(math.Round(n)))
	}
	text := words.T("weather.line", lang.V{"city": a.City, "temp": number(temp), "humidity": number(now["humidity_percent"]),
		"wind": number(now["wind_speed"]), "time": b.c.Now().In(b.c.Zone).Format("15:04")})
	return iconWeather + " " + strings.TrimSpace(text), nil
}
