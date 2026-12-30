package bot

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// The icons code chooses: one for a kind of answer, one for each button. The
// premium pack stands in for them where the owner may use it.
const (
	iconPrice   = "💰"
	iconNews    = "📰"
	iconWeather = "🌐"
	iconSport   = "🔥"
	iconWish    = "⏰"
	iconTrue    = "✅"
	iconFalse   = "❌"
	iconDoubt   = "⚠️"

	iconMore    = "➕"
	iconLess    = "↩️"
	iconFresh   = "🔄"
	iconCopy    = "📋"
	iconCancel  = "❌"
	iconPrivate = "🔒"
	iconHere    = "💬"

	kindPrice = "price"
	// maxCopy is the longest value a copy button takes.
	maxCopy = 256
)

type plainKey struct{}

// PlainEmoji reports a send whose chat has custom emoji switched off.
func PlainEmoji(ctx context.Context) bool { return ctx.Value(plainKey{}) != nil }

func emojiChoice(ctx context.Context, v visit) context.Context {
	if v.set.Features.PremiumEmoji {
		return ctx
	}
	return context.WithValue(ctx, plainKey{}, true)
}

func icon(kind, verdict string) string {
	switch kind {
	case kindPrice:
		return iconPrice
	case bank.KindNews:
		return iconNews
	case bank.KindWeather:
		return iconWeather
	case bank.KindSport:
		return iconSport
	case bank.KindClaim:
		switch verdict {
		case bank.True:
			return iconTrue
		case bank.False:
			return iconFalse
		}
		return iconDoubt
	}
	return ""
}

// changes reports a kind whose answer goes old.
func changes(kind string) bool {
	switch kind {
	case kindPrice, bank.KindNews, bank.KindWeather, bank.KindSport, bank.KindSchedule, bank.KindEvent, bank.KindClaim:
		return true
	}
	return false
}

// visible is the text of an answer as it is shown: its icon first and, for one
// from memory that may have changed, when it was checked.
func (b *Bot) visible(v visit, res agent.Result) string {
	text := res.Text
	mark := icon(res.Kind, "")
	if res.Checked != nil {
		mark = icon(bank.KindClaim, res.Checked.Verdict)
	}
	if mark != "" && text != "" {
		text = mark + " " + text
	}
	// A price has its time on its lines; a claim's card says its own date.
	if res.Stored && changes(res.Kind) && res.Kind != kindPrice && res.Kind != bank.KindClaim && !res.CheckedAt.IsZero() {
		at := res.CheckedAt.In(b.c.Zone)
		when := at.Format("15:04")
		if at.Format("0102") != b.c.Now().In(b.c.Zone).Format("0102") {
			when = at.Format("01-02 15:04")
		}
		text += "\n\n" + v.words.T("answer.checked", lang.V{"time": when})
	}
	return text
}

var codeRE = regexp.MustCompile("`([^`\n]+)`")

// copyable is the one value of an answer worth copying.
func copyable(text string) string {
	got := codeRE.FindAllStringSubmatch(text, 3)
	if len(got) != 1 || strings.Contains(text, "```") {
		return ""
	}
	n := utf8.RuneCountInString(got[0][1])
	if n < 4 || n > maxCopy {
		return ""
	}
	return got[0][1]
}

// maxNext is how many follow-up questions an answer offers: more is clutter.
const maxNext = 1

// keyboard is the buttons that do something for this answer.
func (b *Bot) keyboard(v visit, id int64, d store.AnswerData, opened bool) *botkit.Kb {
	key := itoa(id)
	main := b.mainButtons(v, id, d, opened)
	kb := botkit.NewKb()
	if v.group != nil {
		// In a group at most one row.
		return kb.Row(main[:min(len(main), 2)]...)
	}
	kb.Pack(main...)
	if v.set.Features.Followups {
		for i, q := range d.Next {
			kb.Row(botkit.Btn(clipRunes(q, 40), "nx:"+key+":"+itoa(int64(i))))
		}
	}
	return kb
}

// mainButtons are more or less, fresh and copy, as far as each applies.
func (b *Bot) mainButtons(v visit, id int64, d store.AnswerData, opened bool) []tg.InlineKeyboardButton {
	key := itoa(id)
	var main []tg.InlineKeyboardButton
	switch {
	case d.More != "" && opened:
		main = append(main, botkit.Btn(iconLess+" "+v.words.T("button.less"), "less:"+key))
	case d.More != "":
		main = append(main, botkit.Btn(iconMore+" "+v.words.T("button.more"), "more:"+key))
	}
	if v.set.Features.RefreshButton && changes(d.Kind) && (d.Question != "" || d.News != "" || len(d.Items) > 0 || d.Kind == bank.KindClaim) {
		main = append(main, botkit.Btn(iconFresh+" "+v.words.T("button.fresh"), "fresh:"+key))
	}
	if value := copyable(d.Text); value != "" && id != 0 {
		main = append(main, botkit.CopyBtn(iconCopy+" "+v.words.T("button.copy"), value))
	}
	return main
}

// links are the pages of an answer, kept and never shown unasked.
func links(list []tools.Source) []store.Link {
	var out []store.Link
	for _, s := range list {
		out = append(out, store.Link{Title: s.Title, URL: s.URL})
	}
	return slices.Clip(out[:min(len(out), 5)])
}

// recordAnswer keeps what the buttons of an answer open; 0 when it could not.
func (b *Bot) recordAnswer(ctx context.Context, v visit, res agent.Result, shown string) (int64, store.AnswerData) {
	d := store.AnswerData{Text: shown, More: res.More, Sources: links(res.Sources), Kind: res.Kind, Lang: askedLang(v, res.Question),
		Question: res.Question, News: res.News, Items: res.Items, CheckedAt: res.CheckedAt}
	if v.set.Features.Followups {
		for _, q := range res.Next {
			if q = strings.TrimSpace(format.Latin(q)); q != "" && len(d.Next) < maxNext && !b.c.Leaks.Leaks(q) && bank.Publishable(q) {
				d.Next = append(d.Next, q)
			}
		}
	}
	entry := res.Entry
	if res.Checked != nil && entry == 0 {
		entry, d.Kind = res.Checked.ID, bank.KindClaim
	}
	id, err := b.c.Store.SaveAnswer(ctx, store.Answer{Chat: v.chat, User: v.user.ID, Entry: entry, Data: d, Created: b.c.Now()})
	if err != nil {
		b.c.Log.Warn("answer not recorded", "err", err)
		return 0, store.AnswerData{Text: shown}
	}
	return id, d
}

// render writes a text and its keyboard into the message msg (0: a new reply)
// and returns the message it is in, 0 when that is not known.
func (b *Bot) render(ctx context.Context, v visit, msg int64, text string, kb *botkit.Kb) int64 {
	var markup *tg.InlineKeyboardMarkup
	if kb != nil {
		markup = kb.Markup()
	}
	page := format.Page{Blocks: format.Parse(text)}
	if at, ok := b.rich(ctx, v, msg, page, format.RTL(text), markup); ok {
		return at
	}
	return b.plain(ctx, v, msg, page, markup)
}
