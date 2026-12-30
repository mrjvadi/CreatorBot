package groupbot

import (
	"context"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/monitor/internal/switches"
)

// The test and restart buttons of a bot's card. Each has a switch, asked
// again at the press.

// allowed says whether a button's switch is still on, and tells the person
// when it is not.
func (b *Bot) allowed(ctx context.Context, p press, key string) (bool, error) {
	on, err := b.Store.Switches(ctx)
	if err != nil || switches.Set(on).On(key) {
		return err == nil, err
	}
	return false, b.say(ctx, p.q.Message, b.Lang.T("support.off"), nil)
}

// refused is what to tell a person when creator says no; "" when the failure
// is not one of its answers.
func (b *Bot) refused(err error) string {
	switch {
	case errorsv1.Reason(err) == creatorv1.ReasonTooSoon:
		return b.Lang.T("support.toosoon")
	case errorsv1.CodeOf(err) == errorsv1.CodeFailedPrecondition:
		return b.Lang.T("support.notnow")
	case errorsv1.CodeOf(err) == errorsv1.CodeNotFound:
		return b.Lang.T("bot.notfound")
	}
	return ""
}

// answer says why an action did not happen; the error stays for the record.
func (b *Bot) answer(ctx context.Context, p press, err error) error {
	if text := b.refused(err); text != "" {
		if sayErr := b.say(ctx, p.q.Message, text, nil); sayErr != nil {
			return sayErr
		}
	}
	return err
}

func (b *Bot) testBot(ctx context.Context, p press) error {
	if ok, err := b.allowed(ctx, p, switches.Test); !ok {
		return err
	}
	rep, err := b.Directory.Check(ctx, p.arg())
	if err != nil {
		return b.answer(ctx, p, err)
	}
	lines := []string{b.Lang.T("check.head"), b.head(ctx, p.arg())}
	for _, s := range rep.Steps {
		lines = append(lines, b.checkLine(s))
	}
	return b.say(ctx, p.q.Message, strings.Join(lines, "\n"), nil)
}

// resultMarks are symbols, not words: the same in every language.
var resultMarks = map[string]string{ //nolint:gochecknoglobals // never written
	creatorv1.ResultOK: "✅", creatorv1.ResultBad: "❌", creatorv1.ResultUnknown: "❔",
}

// checkLine is one step in plain words. A step or code this monitor does not
// know keeps its own word.
func (b *Bot) checkLine(s creatorv1.CheckStep) string {
	word := func(prefix, code string) string {
		if text := b.Lang.T(prefix + code); text != "…" { // the kit's word for a missing key
			return text
		}
		return botkit.Esc(code)
	}
	mark, known := resultMarks[s.Result]
	if !known {
		mark = resultMarks[creatorv1.ResultUnknown]
	}
	if s.Code == creatorv1.CodeStepPolling {
		mark = "ℹ️" // a way of working, not a doubt
	}
	line := mark + " " + word("step.", s.Step)
	if s.Code != "" {
		line += ": " + word("code.", s.Code)
	}
	return line
}

func (b *Bot) askRestart(ctx context.Context, p press) error {
	if ok, err := b.allowed(ctx, p, switches.Restart); !ok {
		return err
	}
	return b.ask(ctx, p.q.Message, p.q.From.ID, b.Lang.T("ask.restart", lang.V{"bot": b.head(ctx, p.arg())}),
		b.Lang.T("btn.dorestart"), "yw:"+p.arg())
}

func (b *Bot) restart(ctx context.Context, p press) error {
	if ok, err := b.allowed(ctx, p, switches.Restart); !ok {
		return err
	}
	if err := b.Directory.Restart(ctx, p.arg(), by(p.q.From)); err != nil {
		return b.answer(ctx, p, err)
	}
	return b.done(ctx, p, b.Lang.T("done.restart", lang.V{"bot": b.head(ctx, p.arg())}))
}
