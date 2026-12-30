package groupbot

import (
	"context"
	"errors"
	"regexp"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/monitor/internal/store"
)

// serviceName is what a central service may be called; it also keeps callback
// data short.
var serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,39}$`) //nolint:gochecknoglobals // never written

func (b *Bot) forgetCommand(ctx context.Context, r request) error {
	if !serviceName.MatchString(r.arg) {
		return b.say(ctx, r.msg, b.Lang.T("forget.usage"), nil)
	}
	return b.ask(ctx, r.msg, r.msg.From.ID, b.Lang.T("ask.forget", lang.V{"name": r.arg}), b.Lang.T("btn.forget"), "yf:"+r.arg)
}

func (b *Bot) askForget(ctx context.Context, p press) error {
	if !serviceName.MatchString(p.arg()) {
		return errors.New("groupbot: not a service name")
	}
	return b.ask(ctx, p.q.Message, p.q.From.ID, b.Lang.T("ask.forget", lang.V{"name": p.arg()}), b.Lang.T("btn.forget"),
		"yf:"+p.arg())
}

func (b *Bot) forget(ctx context.Context, p press) error {
	name := botkit.Esc(p.arg())
	switch err := b.Store.Forget(ctx, p.arg(), b.Now()); {
	case errors.Is(err, store.ErrStillThere):
		return b.done(ctx, p, b.Lang.T("forget.running"))
	case errors.Is(err, store.ErrNotFound):
		return b.done(ctx, p, b.Lang.T("forget.unknown"))
	case err != nil:
		return err
	}
	return b.done(ctx, p, b.Lang.T("done.forget", lang.V{"name": name}))
}
