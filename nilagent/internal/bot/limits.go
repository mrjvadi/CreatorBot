package bot

import (
	"context"
	"errors"

	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/store"
)

// spend counts one question against the limits that hold where it was asked,
// and says so when one is used up. A platform admin has none.
func (b *Bot) spend(ctx context.Context, v visit) (bool, error) {
	if v.group != nil {
		return b.spendGroup(ctx, v)
	}
	limit, windowLimit := v.set.Access.DailyLimit, v.set.Access.FiveHourLimit
	if v.admin {
		limit, windowLimit = 0, 0
	}
	ok, err := b.c.Store.SpendWithWindow(ctx, v.user.ID, b.today(), limit, windowLimit, b.c.Now())
	if errors.Is(err, store.ErrFiveHourLimit) {
		return b.windowLimited(ctx, v)
	}
	if err != nil || ok {
		return ok, err
	}
	if err := b.limited(ctx, v); err != nil {
		return false, err
	}
	return false, b.say(ctx, v.chat, v.words.T("limit.daily", lang.V{"limit": v.set.Access.DailyLimit}))
}

// spendGroup is silent when over, apart from one notice an hour.
func (b *Bot) spendGroup(ctx context.Context, v visit) (bool, error) {
	now := b.c.Now()
	windowLimit := v.set.Access.FiveHourLimit
	limit, personLimit, total := v.group.Settings.DailyLimit, v.group.Settings.PersonDailyLimit, v.set.Groups.DailyLimit
	if v.admin {
		limit, personLimit, total, windowLimit = 0, 0, 0, 0
	}
	ok := v.admin || b.pace.allow(v.chat, v.user.ID, now)
	var err error
	if ok {
		ok, err = b.c.Store.SpendGroupWithWindow(ctx, v.chat, v.user.ID, b.today(), limit, personLimit, total, windowLimit, now)
	}
	if errors.Is(err, store.ErrFiveHourLimit) {
		return b.windowLimited(ctx, v)
	}
	if err != nil || ok {
		return ok, err
	}
	if err := b.limited(ctx, v); err != nil {
		return false, err
	}
	if !b.pace.notice(v.chat, now) {
		return false, nil
	}
	return false, b.line(ctx, v, v.words.T("group.limited"))
}

func (b *Bot) limited(ctx context.Context, v visit) error {
	return b.c.Store.AddRun(ctx, store.Run{User: v.user.ID, Chat: v.runChat(), Started: b.c.Now(), Outcome: store.Limited})
}

// runChat is the chat a run is recorded for: the group, or 0 in private.
func (v visit) runChat() int64 {
	if v.group != nil {
		return v.chat
	}
	return 0
}

func (b *Bot) windowLimited(ctx context.Context, v visit) (bool, error) {
	if err := b.limited(ctx, v); err != nil {
		return false, err
	}
	if v.group != nil && !b.pace.notice(v.chat, b.c.Now()) {
		return false, nil
	}
	return false, b.line(ctx, v, v.words.T("limit.five_hour", lang.V{"limit": v.set.Access.FiveHourLimit}))
}
