package bot

import (
	"context"
	"strconv"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"
)

const perPage = 5

// pager adds the buttons to the pages before and after from.
func pager(kb *botkit.Kb, v visit, prefix string, from, total int) {
	row := botkit.NewKb()
	if from > 0 {
		row.Pack(botkit.Btn(v.words.T("button.prev"), prefix+strconv.Itoa(from-perPage)))
	}
	if from+perPage < total {
		row.Pack(botkit.Btn(v.words.T("button.next"), prefix+strconv.Itoa(from+perPage)))
	}
	if m := row.Markup(); m != nil {
		for _, r := range m.InlineKeyboard {
			kb.Row(r...)
		}
	}
}

func (b *Bot) confirmClear(ctx context.Context, v visit, edit int64) error {
	t := v.words.T
	list, err := b.knownList(ctx, v)
	if err != nil {
		return err
	}
	sc := page.New("🗑", t("memory.clear")).Text(t("memory.confirm", lang.V{"count": len(list)}))
	kb := botkit.NewKb().Row(botkit.BtnDanger(t("memory.confirm.yes"), "mclear!")).Row(botkit.Btn(t("memory.confirm.no"), "mem:0"))
	return b.show(ctx, v.chat, edit, sc.HTML(), b.keys(ctx, v, "forget", kb))
}

func (b *Bot) remindersScreen(ctx context.Context, v visit, edit int64) error {
	t := v.words.T
	kb := botkit.NewKb()
	sc := page.New("⏱", t("reminders.title"))
	if !v.set.Features.Reminders {
		return b.show(ctx, v.chat, edit, sc.Text(t("reminders.off")).HTML(), b.keys(ctx, v, "reminders", kb.Row(botkit.Btn(t("button.home"), "home"))))
	}
	list, err := b.c.Store.Reminders(ctx, v.user.ID)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		sc.Text(t("reminders.empty"))
	}
	items := []page.Item{}
	// The next ten; later ones follow as these are sent or cancelled.
	for i, r := range list[:min(len(list), 10)] {
		items = append(items, page.Item{Name: strconv.Itoa(i+1) + ". " + v.words.DateTime(r.Due.In(b.c.Zone)), Facts: []string{r.Content}})
		kb.Pack(botkit.Btn(t("reminders.cancel", lang.V{"n": i + 1}), "rdel:"+strconv.FormatInt(r.ID, 10)))
	}
	kb.Row(botkit.Btn(t("button.home"), "home"))
	return b.show(ctx, v.chat, edit, sc.List(items...).HTML(), b.keys(ctx, v, "reminders", kb))
}

func (b *Bot) settingsScreen(ctx context.Context, v visit, edit int64) error {
	t := v.words.T
	length := v.person.Length
	if length == "" {
		length = "normal"
	}
	speak := v.person.Lang
	if speak == "" {
		speak = "auto"
	}
	sc := page.New("⚙️", t("settings.title")).Card(
		page.KV(t("settings.length"), t("length."+length)),
		page.KV(t("settings.language"), t("language."+speak)))
	mark := func(label string, on bool) string {
		if on {
			return "✅ " + label
		}
		return label
	}
	kb := botkit.NewKb()
	kb.Row(botkit.Btn(mark(t("length.short"), length == "short"), "len:short"),
		botkit.Btn(mark(t("length.normal"), length == "normal"), "len:normal"),
		botkit.Btn(mark(t("length.long"), length == "long"), "len:long"))
	kb.Row(botkit.Btn(mark(t("language.auto"), speak == "auto"), "lng:auto"),
		botkit.Btn(mark(t("language.fa"), speak == "fa"), "lng:fa"),
		botkit.Btn(mark(t("language.en"), speak == "en"), "lng:en"))
	if b.briefOffered(v) {
		briefRows(v, sc, kb)
	}
	if v.set.Features.Requests {
		kb.Row(botkit.Btn(t("button.requests"), "rq"))
	}
	kb.Row(botkit.Btn(t("button.home"), "home"))
	return b.show(ctx, v.chat, edit, sc.HTML(), b.keys(ctx, v, "settings", kb))
}

// briefRows adds the daily brief's state and hours to the settings screen.
func briefRows(v visit, sc *page.Page, kb *botkit.Kb) {
	t := v.words.T
	state := t("brief.off")
	if v.person.BriefOn {
		state = t("brief.at", lang.V{"hour": v.person.BriefHour})
	}
	sc.Card(page.KV(t("settings.brief"), state))
	row := []tg.InlineKeyboardButton{}
	for _, h := range briefHours() {
		label := strconv.Itoa(h) + ":00"
		if v.person.BriefOn && v.person.BriefHour == h {
			label = "✅ " + label
		}
		row = append(row, botkit.Btn(label, "brief:"+strconv.Itoa(h)))
	}
	kb.Row(row...)
	if v.person.BriefOn {
		kb.Row(botkit.Btn(t("brief.stop"), "brief:off"))
	}
}
