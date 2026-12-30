package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/store"
)

// wishPress takes a button of a wish. Only the one who asked may press.
func (b *Bot) wishPress(ctx context.Context, v visit, q *tg.CallbackQuery) error {
	parts := strings.Split(q.Data, ":")
	if len(parts) < 2 {
		return nil
	}
	id, _ := strconv.ParseInt(parts[1], 10, 64)
	rem, err := b.c.Store.Reminder(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		b.toast(ctx, q, v.words.T("wish.gone"))
		return nil
	}
	if err != nil {
		return err
	}
	if rem.User != q.From.ID {
		b.toast(ctx, q, v.words.T("wish.notyours"))
		return nil
	}
	b.toast(ctx, q, "")
	msg := q.Message.MessageID
	switch parts[0] {
	case "wcancel":
		if err := b.c.Store.CancelReminder(ctx, rem.User, rem.ID); err != nil {
			return err
		}
		_, err = b.put(ctx, v, msg, b.wishWords(rem).T("wish.cancelled"), nil)
	case "wh":
		rem.Asking = ""
		if err = b.c.Store.SetReminder(ctx, rem); err == nil {
			_, err = b.confirmWish(ctx, v, rem, "wish.here", msg)
		}
	case "wp":
		err = b.choosePrivate(ctx, v, rem, msg)
	case "wt":
		err = b.chooseTime(ctx, v, rem, parts[len(parts)-1], msg)
	}
	return err
}

func (b *Bot) chooseTime(ctx context.Context, v visit, rem store.Reminder, choice string, msg int64) error {
	now := b.c.Now().In(b.c.Zone)
	switch choice {
	case "30":
		rem.Due = now.Add(30 * time.Minute)
	case "60":
		rem.Due = now.Add(time.Hour)
	default:
		rem.Due = time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, b.c.Zone).AddDate(0, 0, 1)
	}
	rem.Asking = ""
	if v.group != nil {
		rem.Asking = "place"
	}
	if err := b.c.Store.SetReminder(ctx, rem); err != nil {
		return err
	}
	if v.group != nil {
		return b.askPlace(ctx, v, rem, msg)
	}
	_, err := b.confirmWish(ctx, v, rem, "wish.here", msg)
	return err
}

// modelWishes confirms, or asks the place of, reminders the model set.
func (b *Bot) modelWishes(ctx context.Context, v visit, msg int64, ids []int64) {
	for i, id := range ids {
		rem, err := b.c.Store.Reminder(ctx, id)
		if err != nil {
			b.c.Log.Warn("reminder", "err", err)
			continue
		}
		if i > 0 {
			msg = 0
		}
		rem.Origin, rem.Asker = v.reply, v.user.FirstName
		if rem.Lang == "" {
			rem.Lang = screenLang(v.set, v.person)
		}
		if rem.Tool != "" {
			rem.Content = b.wishWords(rem).T("wish.price", lang.V{"items": itemNames(b.wishWords(rem), rem.Lang, argItems(rem.Args))})
		}
		if err := b.c.Store.Settle(ctx, rem); err != nil {
			b.c.Log.Warn("reminder", "err", err)
		}
		if rem.Asking == "place" {
			err = b.askPlace(ctx, v, rem, msg)
		} else {
			_, err = b.confirmWish(ctx, v, rem, "wish.here", msg)
		}
		if err != nil {
			b.c.Log.Info("send", "err", err)
		}
	}
}

func argItems(args string) []string {
	var a struct {
		Items []string `json:"items"`
	}
	if json.Unmarshal([]byte(args), &a) != nil {
		return nil
	}
	return a.Items
}

// unanswered keeps where they were asked the wishes whose buttons were left.
func (b *Bot) unanswered(ctx context.Context) {
	list, err := b.c.Store.Unanswered(ctx, b.c.Now())
	if err != nil {
		b.c.Log.Warn("reminders", "err", err)
		return
	}
	for _, rem := range list {
		if rem.Ask == 0 {
			continue
		}
		text, kb := b.wishWords(rem).T("wish.dropped"), (*tg.InlineKeyboardMarkup)(nil)
		if rem.Asking == "place" {
			text, kb = b.wishLine("wish.kept.here", rem), b.cancelKeys(ctx, visit{person: store.Person{Lang: rem.Lang}}, rem)
		}
		v := visit{chat: rem.Chat, user: tg.User{ID: rem.User}}
		if _, err := b.put(ctx, v, rem.Ask, text, kb); err != nil {
			b.c.Log.Info("send", "err", err)
		}
	}
}
