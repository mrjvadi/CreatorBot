package bot

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/store"
)

// toast answers a press with a short notice, "" for none.
func (b *Bot) toast(ctx context.Context, q *tg.CallbackQuery, text string) {
	if err := b.c.TG.AnswerCallbackQuery(ctx, q.ID, text, false); err != nil {
		b.c.Log.Debug("answerCallbackQuery", "err", err)
	}
}

// answerPress takes a button under an answer. handled is false for another one.
func (b *Bot) answerPress(base, ctx context.Context, v visit, q *tg.CallbackQuery) (handled bool, err error) {
	name, arg, _ := strings.Cut(q.Data, ":")
	if name != "more" && name != "less" && name != "fresh" && name != "nx" {
		return false, nil
	}
	rowID, part, _ := strings.Cut(arg, ":")
	id, _ := strconv.ParseInt(rowID, 10, 64)
	a, err := b.c.Store.AnswerByID(ctx, v.chat, id)
	if errors.Is(err, store.ErrNotFound) {
		b.toast(ctx, q, v.words.T("answer.gone"))
		return true, nil
	}
	if err != nil {
		return true, err
	}
	switch name {
	case "more", "less":
		b.toast(ctx, q, "")
		b.open(ctx, v, q.Message.MessageID, a, name == "more")
	case "nx":
		b.toast(ctx, q, "")
		return true, b.followup(base, ctx, v, a, part)
	case "fresh":
		return true, b.refresh(base, ctx, v, q, a)
	}
	return true, nil
}

// followup asks one of an answer's next questions, for who pressed it.
func (b *Bot) followup(base, ctx context.Context, v visit, a store.Answer, part string) error {
	n, err := strconv.Atoi(part)
	if err != nil || n < 0 || n >= len(a.Data.Next) || !v.set.Features.Followups {
		return nil //nolint:nilerr // a button nobody made
	}
	return b.submit(base, ctx, v, request{text: a.Data.Next[n], own: true})
}

// open shows or closes the part behind the button, in the same message. It asks
// no model.
func (b *Bot) open(ctx context.Context, v visit, msg int64, a store.Answer, more bool) {
	text := a.Data.Text
	if more {
		text += "\n\n" + a.Data.More
	}
	ctx = emojiChoice(ctx, v)
	b.render(ctx, v, msg, text, b.keyboard(v, a.ID, a.Data, more))
}

// refresh runs an answer anew, into its own message.
func (b *Bot) refresh(base, ctx context.Context, v visit, q *tg.CallbackQuery, a store.Answer) error {
	if !v.set.Features.RefreshButton {
		b.toast(ctx, q, "")
		return nil
	}
	now := b.c.Now()
	at := func(t time.Time) string { return t.In(b.c.Zone).Format("15:04") }
	msg := q.Message.MessageID
	switch {
	case len(a.Data.Items) > 0:
		b.refreshPrice(ctx, v, q, a)
		return nil
	case a.Data.Kind == bank.KindClaim && a.Entry != 0:
		b.toast(ctx, q, "")
		return b.again(base, ctx, v, a.Entry)
	}
	checked := a.Data.CheckedAt
	if e, err := b.c.Store.Entry(ctx, a.Entry); a.Entry != 0 && err == nil {
		checked = e.CheckedAt
	}
	key := a.Entry
	if key == 0 {
		key = -a.ID
	}
	// Once in a while for everybody, however many press.
	if now.Sub(checked) < freshFor || !b.refreshes.claim(key, now) {
		b.toast(ctx, q, freshRecent(v, at(checked)))
		return nil
	}
	b.toast(ctx, q, v.words.T("fresh.running"))
	r := request{text: a.Data.Question, own: true, fresh: true, edit: msg}
	if a.Data.News != "" {
		r.text, r.quoted, r.own, r.forwarded = replyTask, a.Data.News, false, true
	}
	return b.submit(base, ctx, v, r)
}

// refreshPrice writes the prices again; within priceFor they are the same.
func (b *Bot) refreshPrice(ctx context.Context, v visit, q *tg.CallbackQuery, a store.Answer) {
	now := b.c.Now()
	if now.Sub(a.Data.CheckedAt) < priceFor {
		b.toast(ctx, q, freshRecent(v, a.Data.CheckedAt.In(b.c.Zone).Format("15:04")))
		return
	}
	res, ok := b.priceAnswer(ctx, b.c.Words.Printer(a.Data.Lang), a.Data.Lang, a.Data.Items)
	if !ok {
		b.toast(ctx, q, v.words.T("run.failed"))
		return
	}
	b.toast(ctx, q, "")
	res.Question, res.Stored = a.Data.Question, false
	b.deliver(ctx, v, q.Message.MessageID, res)
}

// sourceRecent is how long after an answer "where from?" means that one.
const sourceRecent = 10 * time.Minute

// askedAbout is the answer a message speaks of: the one replied to, else the
// person's last one, just now.
func (b *Bot) askedAbout(ctx context.Context, v visit, r request) (store.Answer, bool) {
	var a store.Answer
	var err error
	switch {
	case r.replyToMe:
		a, err = b.c.Store.AnswerByMessage(ctx, v.chat, r.replyMsg)
	case r.quoted == "":
		a, err = b.c.Store.LastAnswer(ctx, v.talk(), b.c.Now().Add(-sourceRecent))
	default:
		return a, false
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		b.c.Log.Warn("answer", "err", err)
	}
	return a, err == nil
}

// aboutAnswer takes what code answers about an earlier answer, without the
// model: where it is from, and that it is wrong.
func (b *Bot) aboutAnswer(base, ctx context.Context, v visit, r request, words string) (bool, error) {
	switch {
	case !r.own || r.document != nil || r.media != nil:
		return false, nil
	case sourceAsked(words):
		a, ok := b.askedAbout(ctx, v, r)
		if !ok {
			return false, nil
		}
		return true, b.sayLinks(ctx, v, r, a)
	case learned.Wrong(words):
		a, ok := b.askedAbout(ctx, v, r)
		if !ok || a.Entry == 0 || a.Data.Question == "" {
			return false, nil
		}
		return true, b.askAgain(base, ctx, v, a)
	}
	return false, nil
}

// sayLinks sends the pages of an answer, at most five, the title as the link.
func (b *Bot) sayLinks(ctx context.Context, v visit, r request, a store.Answer) error {
	var lines []string
	for _, l := range a.Data.Sources[:min(len(a.Data.Sources), 5)] {
		title := strings.NewReplacer("[", "(", "]", ")", "*", "", "`", "").Replace(l.Title)
		if strings.TrimSpace(title) == "" {
			title = l.URL
		}
		lines = append(lines, "- ["+title+"]("+strings.NewReplacer("(", "%28", ")", "%29").Replace(l.URL)+")")
	}
	text := v.words.T("sources.none")
	if len(lines) > 0 {
		text = strings.Join(slices.Clip(lines), "\n")
	}
	b.render(ctx, v, 0, text, nil)
	return b.record(ctx, v, r, "", "sources")
}

// askAgain drops an entry somebody says is wrong and asks its question anew. A
// locked one stays.
func (b *Bot) askAgain(base, ctx context.Context, v visit, a store.Answer) error {
	e, err := b.c.Store.Entry(ctx, a.Entry)
	if err == nil && !e.Locked {
		err = b.c.Store.DeleteEntry(ctx, e.ID)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	r := request{text: a.Data.Question, own: true, fresh: true}
	if a.Data.News != "" {
		r.text, r.quoted, r.own, r.forwarded = replyTask, a.Data.News, false, true
	}
	return b.submit(base, ctx, v, r)
}
