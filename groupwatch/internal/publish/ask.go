package publish

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/store"
)

// Persian texts the owner sees. Nothing in them says a group is scored.
const (
	textStart = "سلام! من ربات تبلیغات گروه‌ها هستم.\n\n" +
		"من را در گروه‌تان ادمین کنید تا بتوانم تبلیغ‌های پلتفرم را (با اجازهٔ شما) آنجا بگذارم و درآمدش را به شما برسانم.\n\n" +
		"وقتی تبلیغی برای گروه‌تان آماده شد، پیش‌نمایشش را همین‌جا برایتان می‌فرستم و با دکمهٔ «بگذار» یا «نه» تصمیم می‌گیرید."
	textAsk      = "پیشنهاد تبلیغ برای گروه «%s»\n\n%s\n\nاین تبلیغ در گروه گذاشته شود؟ (تا 2 ساعت فرصت دارید؛ بدون پاسخ، رد می‌شود.)"
	btnYes       = "بگذار"
	btnNo        = "نه"
	toastYes     = "ثبت شد: تبلیغ گذاشته می‌شود."
	toastNo      = "ثبت شد: تبلیغ گذاشته نمی‌شود."
	toastInvalid = "این درخواست دیگر معتبر نیست."
)

// callback data: "a:y:<ask row id>" / "a:n:<ask row id>", well under Telegram's 64 bytes.
const (
	cbPrefix = "a:"
	cbYes    = "y"
	cbNo     = "n"
)

// Ask sends the owner a preview with «بگذار» / «نه». The answer comes later,
// as an event, from Callback or from Expire.
func (p *Publisher) Ask(ctx context.Context, req publisherv1.AskRequest) (publisherv1.AskReply, error) {
	if err := req.Validate(); err != nil {
		return publisherv1.AskReply{}, errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())
	}
	chat, err := p.Store.Chat(ctx, req.ChatID)
	if err != nil || !chat.Active || chat.Owner != req.Owner {
		return publisherv1.AskReply{}, errorsv1.New(errorsv1.CodePermissionDenied, "the person is not this group's owner")
	}
	started, err := p.Store.OwnerStarted(ctx, req.Owner)
	if err != nil {
		return publisherv1.AskReply{}, err
	}
	if !started {
		return publisherv1.AskReply{Delivered: false, Reason: publisherv1.ReasonNotStarted}, nil
	}
	ask, err := p.Store.CreateAsk(ctx, store.Ask{AskID: req.AskID, Campaign: req.Campaign, ChatID: req.ChatID, Owner: req.Owner, ExpiresAt: req.ExpiresAt})
	if err != nil {
		return publisherv1.AskReply{}, err
	}
	if ask.MessageID != 0 || ask.State != store.AskPending {
		return publisherv1.AskReply{Delivered: true}, nil // a retried request
	}
	return p.deliver(ctx, req, ask)
}

func (p *Publisher) deliver(ctx context.Context, req publisherv1.AskRequest, ask store.Ask) (publisherv1.AskReply, error) {
	body := strings.TrimSpace(strings.TrimSpace(req.Title) + "\n" + strings.TrimSpace(req.Text))
	text := fmt.Sprintf(textAsk, req.ChatTitle, body)
	id := strconv.FormatInt(ask.ID, 10)
	kb := &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{{
		{Text: btnYes, CallbackData: cbPrefix + cbYes + ":" + id, Style: "success"},
		{Text: btnNo, CallbackData: cbPrefix + cbNo + ":" + id, Style: "danger"},
	}}}
	msg, err := retry(ctx, p, func() (tg.Message, error) {
		return p.send(ctx, req.Owner, text, req.PhotoURL, tg.SendOpts{ReplyMarkup: kb})
	})
	if err != nil {
		if delErr := p.Store.DeleteAsk(ctx, ask.ID); delErr != nil {
			p.Log.Warn("ask cleanup failed", "ask", ask.ID, "err", delErr)
		}
		var api *tg.APIError
		if errors.As(err, &api) && api.IsBlocked() {
			return publisherv1.AskReply{Delivered: false, Reason: publisherv1.ReasonBlocked}, nil
		}
		return publisherv1.AskReply{}, telegramError("ask", err)
	}
	if err := p.Store.SetAskMessage(ctx, ask.ID, msg.MessageID); err != nil {
		p.Log.Warn("ask message id not stored", "ask", ask.ID, "err", err)
	}
	return publisherv1.AskReply{Delivered: true}, nil
}

// Callback handles a press of «بگذار» / «نه». Only the owner the ask was sent
// to, and only once, before it lapses, can answer it.
func (p *Publisher) Callback(ctx context.Context, cb *tg.CallbackQuery) error {
	answer, id, ok := parseCallback(cb.Data)
	if !ok {
		return nil
	}
	ask, err := p.Store.Answer(ctx, id, cb.From.ID, p.Now())
	if err != nil {
		if store.IsNotFound(err) {
			return p.TG.AnswerCallbackQuery(ctx, cb.ID, toastInvalid, true)
		}
		return err
	}
	p.answered(ctx, ask, answer)
	toast := toastNo
	if answer == publisherv1.AnswerYes {
		toast = toastYes
	}
	if ask.MessageID != 0 {
		if err := p.TG.EditMessageReplyMarkup(ctx, ask.Owner, ask.MessageID, nil); err != nil {
			p.Log.Warn("could not clear the ask buttons", "ask", ask.ID, "err", err)
		}
	}
	return p.TG.AnswerCallbackQuery(ctx, cb.ID, toast, false)
}

func parseCallback(data string) (answer string, id int64, ok bool) {
	rest, found := strings.CutPrefix(data, cbPrefix)
	if !found {
		return "", 0, false
	}
	verb, num, found := strings.Cut(rest, ":")
	id, err := strconv.ParseInt(num, 10, 64)
	if !found || err != nil || id <= 0 {
		return "", 0, false
	}
	switch verb {
	case cbYes:
		return publisherv1.AnswerYes, id, true
	case cbNo:
		return publisherv1.AnswerNo, id, true
	}
	return "", 0, false
}

func (p *Publisher) answered(ctx context.Context, ask store.Ask, answer string) {
	ev := publisherv1.AskAnswer{
		BotKind: publisherv1.BotGroup, Bot: p.Bot, AskID: ask.AskID, Campaign: ask.Campaign,
		ChatID: ask.ChatID, Owner: ask.Owner, Answer: answer, At: p.Now(),
	}
	if err := p.Bus.Publish(ctx, publisherv1.SubjAskAnswer, ev); err != nil {
		p.Log.Error("ask answer not published", "ask", ask.AskID, "err", err)
	}
}

// Expire closes asks nobody answered in time: the post is skipped.
func (p *Publisher) Expire(ctx context.Context) {
	asks, err := p.Store.ExpireAsks(ctx, p.Now())
	if err != nil {
		p.Log.Warn("expire asks failed", "err", err)
		return
	}
	for _, a := range asks {
		p.answered(ctx, a, publisherv1.AnswerExpired)
		if a.MessageID != 0 {
			if err := p.TG.EditMessageReplyMarkup(ctx, a.Owner, a.MessageID, nil); err != nil {
				p.Log.Debug("could not clear expired ask buttons", "ask", a.ID, "err", err)
			}
		}
	}
}

// Private handles a private message: /start (and /help) explain the bot and
// record that the person may be written to. Anything else is ignored.
func (p *Publisher) Private(ctx context.Context, m *tg.Message) error {
	if m.Chat.Type != "private" || m.From == nil || m.From.IsBot {
		return nil
	}
	if !strings.HasPrefix(m.Text, "/start") && !strings.HasPrefix(m.Text, "/help") {
		return nil
	}
	if err := p.Store.MarkOwnerStarted(ctx, m.From.ID); err != nil {
		return err
	}
	_, err := retry(ctx, p, func() (tg.Message, error) {
		return p.TG.SendMessageOpts(ctx, m.Chat.ID, textStart, tg.SendOpts{})
	})
	return err
}
