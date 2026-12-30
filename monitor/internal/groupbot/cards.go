package groupbot

import (
	"cmp"
	"context"
	"math"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/store"
)

func title(bot creator.Bot) string {
	if bot.Username != "" {
		return "@" + strings.TrimPrefix(bot.Username, "@")
	}
	return cmp.Or(bot.Title, bot.ID)
}

// card is what is shown of one customer's bot.
func (b *Bot) card(ctx context.Context, bot creator.Bot) (string, error) {
	seen, err := b.Store.Component(ctx, "bot:"+bot.ID)
	if err != nil {
		seen.State = ""
	}
	errs, err := b.Store.ComponentErrors(ctx, "bot:"+bot.ID, 1)
	if err != nil {
		return "", err
	}
	last := b.Lang.T("card.noerror")
	if len(errs) > 0 {
		last = b.Lang.T("card.error", lang.V{"why": b.why(errs[0]), "time": b.Lang.Relative(errs[0].LastAt, b.Now())})
	}
	users := b.Lang.T("card.users.unknown")
	n, err := b.Store.Users(ctx, "bot:"+bot.ID)
	if err != nil {
		return "", err
	}
	if n != nil {
		users = b.Lang.Int(int64(*n))
	}
	return b.Lang.T("card", lang.V{
		"users": users,
		"name":  botkit.Esc(title(bot)), "id": botkit.Esc(bot.ID), "owner": botkit.Esc(bot.Owner), "product": botkit.Esc(bot.Product),
		"version": botkit.Esc(bot.Version), "state": b.Lang.T(stateKey(bot.Health, seen.State)),
		"error": last, "term": b.term(bot),
	}), nil
}

// stateKey folds creator's health with what the agent last reported.
func stateKey(health, seen string) string {
	switch {
	case health == "stopped":
		return "card.off"
	case seen == alert.StateFailed || health == "unhealthy":
		return "card.broken"
	case health == "healthy" || seen == alert.StateRunning:
		return "card.on"
	}
	return "card.unknown"
}

// term is how much is left of the subscription.
func (b *Bot) term(bot creator.Bot) string {
	now := b.Now()
	switch {
	case bot.Free:
		return b.Lang.T("term.free")
	case bot.ExpiresAt.IsZero():
		return b.Lang.T("term.unknown")
	case bot.ExpiresAt.After(now):
		return b.Lang.T("term.days", lang.V{"count": int(math.Ceil(bot.ExpiresAt.Sub(now).Hours() / 24))})
	case bot.GraceUntil.After(now):
		return b.Lang.T("term.grace")
	}
	return b.Lang.T("term.ended")
}

// causes are the plain words for an error, by what its text mentions; the
// first that matches wins.
var causes = []struct { //nolint:gochecknoglobals // never written
	key   string
	words []string
}{
	{"why.token", []string{"unauthorized", "401", "invalid token"}},
	{"why.flood", []string{"too many requests", "429", "flood"}},
	{"why.forbidden", []string{"forbidden", "403", "bot was blocked", "not enough rights"}},
	{"why.webhook", []string{"webhook"}},
	{"why.db", []string{"postgres", "database", "sqlstate", "sql:"}},
	{"why.internal", []string{"nats", "redis"}},
	{"why.network", []string{"timeout", "deadline", "connection refused", "connection reset", "no such host", "eof"}},
}

func (b *Bot) why(g monitorv1.ErrorGroup) string {
	switch g.Kind {
	case monitorv1.EventPanic:
		return b.Lang.T("why.crash")
	case store.EventExit:
		return b.Lang.T("why.exit")
	}
	text := strings.ToLower(g.Message + " " + g.Error + " " + g.Code)
	for _, c := range causes {
		for _, w := range c.words {
			if strings.Contains(text, w) {
				return b.Lang.T(c.key)
			}
		}
	}
	return b.Lang.T("why.other")
}

// head is one bot by @username, with its owner and instance id.
func (b *Bot) head(ctx context.Context, id string) string {
	return deliver.Head(b.Lang, id, b.Directory.Names(ctx, []string{id})[id])
}

// named is the alerts with their bots called by @username, in one read.
func (b *Bot) named(ctx context.Context, alerts ...store.Alert) []store.Alert {
	var ids []string
	for _, a := range alerts {
		if id := deliver.AboutBot(a.Alert); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return alerts
	}
	names := b.Directory.Names(ctx, ids)
	for i := range alerts {
		alerts[i].Alert = deliver.Name(alerts[i].Alert, names)
	}
	return alerts
}

func (b *Bot) since(t time.Time) string { return b.Lang.Relative(t, b.Now()) }
