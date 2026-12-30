package bot

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// A claim checked this recently is not checked again on a press.
const againAfter = time.Hour

// askedLang is the language of a question: Persian when it holds Persian
// letters, else English; the person's screens when it holds neither.
func askedLang(v visit, text string) string {
	latin := false
	for _, r := range text {
		if r >= 0x600 && r <= 0x6ff {
			return "fa"
		}
		latin = latin || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
	}
	if latin {
		return "en"
	}
	return screenLang(v.set, v.person)
}

// card writes an entry as an answer, in the entry's own language: the verdict,
// what is right, its date.
func (b *Bot) card(e bank.Entry) string {
	words := b.c.Words.Printer(e.Lang)
	var s strings.Builder
	if e.Kind == bank.KindClaim {
		s.WriteString("**" + words.T("claim."+e.Verdict) + "**\n")
	}
	s.WriteString(e.Answer)
	if e.CorrectText != "" {
		s.WriteString("\n\n" + words.T("claim.correct", lang.V{"text": e.CorrectText}))
	}
	if e.Kind == bank.KindHealth || e.Kind == bank.KindLaw {
		s.WriteString("\n\n" + words.T("bank.caution"))
	}
	if e.ChangedAt != nil {
		s.WriteString("\n\n" + words.T("bank.changed", lang.V{"date": words.Date(e.ChangedAt.In(b.c.Zone))}))
	}
	s.WriteString("\n\n" + words.T("bank.checked", lang.V{"date": words.Date(e.CheckedAt.In(b.c.Zone))}))
	return format.Latin(strings.TrimSpace(s.String()))
}

func sourcesOf(e bank.Entry) []tools.Source {
	out := []tools.Source{}
	for _, s := range e.Sources {
		title := s.Title
		if s.Date != "" {
			title += " · " + s.Date
		}
		out = append(out, tools.Source{Title: title, URL: s.URL})
	}
	return slices.Clip(out[:min(len(out), 5)])
}

// again checks a claim once more when its button is pressed.
func (b *Bot) again(base, ctx context.Context, v visit, id int64) error {
	if b.c.Bank == nil || !v.set.Features.ClaimCheck {
		return nil
	}
	e, err := b.c.Store.Entry(ctx, id)
	if err != nil || e.Kind != bank.KindClaim {
		return b.line(ctx, v, v.words.T("run.expired"))
	}
	if e.Locked || b.c.Now().Sub(e.CheckedAt) < againAfter {
		b.deliver(ctx, v, 0, agent.Result{Text: b.card(e), Sources: sourcesOf(e)})
		return nil
	}
	ok, err := b.spend(ctx, v)
	if err != nil || !ok {
		return err
	}
	added := b.lanes.add(base, v.talk(), func(ctx context.Context) {
		next, err := b.c.Bank.Refresh(ctx, e)
		if err != nil {
			b.tell(ctx, v.chat, v.words.T("run.failed"))
			return
		}
		b.deliver(ctx, v, 0, agent.Result{Text: b.card(next), Sources: sourcesOf(next), Checked: &next})
	})
	if !added {
		return b.line(ctx, v, v.words.T("run.busy"))
	}
	return nil
}
