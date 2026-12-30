package publish

import (
	"context"
	"unicode/utf16"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/store"
)

// captionLimit is Telegram's caption length, in UTF-16 units.
const captionLimit = 1024

// defaultButton is the button's label when the campaign gives none.
const defaultButton = "عضویت در کانال"

// Post publishes an ad into a group. The same Key returns the same message,
// so a retried request never posts twice.
func (p *Publisher) Post(ctx context.Context, req publisherv1.PostRequest) (publisherv1.PostReply, error) {
	if err := req.Validate(); err != nil {
		return publisherv1.PostReply{}, errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())
	}
	if prev, err := p.Store.PostByKey(ctx, req.Key); err == nil {
		return publisherv1.PostReply{MessageID: int(prev.MessageID)}, nil
	} else if !store.IsNotFound(err) {
		return publisherv1.PostReply{}, err
	}
	chat, err := p.Store.Chat(ctx, req.ChatID)
	if err != nil || !chat.Active || !chat.CanPost {
		return publisherv1.PostReply{}, errorsv1.New(errorsv1.CodeFailedPrecondition, "the bot cannot post in this group").WithReason("not_admin")
	}
	text, entities := compose(req)
	opts := tg.SendOpts{CaptionEntities: entities, ReplyMarkup: button(req)}
	msg, err := retry(ctx, p, func() (tg.Message, error) { return p.send(ctx, req.ChatID, text, req.PhotoURL, opts) })
	if err != nil {
		return publisherv1.PostReply{}, telegramError("post", err)
	}
	if err := p.Store.SavePost(ctx, store.Post{Key: req.Key, Campaign: req.Campaign, ChatID: req.ChatID, MessageID: msg.MessageID}); err != nil {
		p.Log.Error("post saved to telegram but not to the store", "campaign", req.Campaign, "chat", req.ChatID, "err", err)
	}
	p.done(ctx, publisherv1.PostDone{Campaign: req.Campaign, ChatID: req.ChatID, MessageID: int(msg.MessageID)})
	return publisherv1.PostReply{MessageID: int(msg.MessageID)}, nil
}

// send posts a photo with a caption when the text fits one, else plain text.
func (p *Publisher) send(ctx context.Context, chat int64, text, photo string, o tg.SendOpts) (tg.Message, error) {
	if photo != "" && utf16Len(text) <= captionLimit {
		return p.TG.SendFileOpts(ctx, chat, "photo", photo, text, o)
	}
	return p.TG.SendMessageOpts(ctx, chat, text, o)
}

func (p *Publisher) done(ctx context.Context, ev publisherv1.PostDone) {
	ev.BotKind, ev.Bot, ev.At = publisherv1.BotGroup, p.Bot, p.Now()
	if err := ev.Validate(); err != nil {
		p.Log.Error("post.done invalid", "err", err)
		return
	}
	if err := p.Bus.Publish(ctx, publisherv1.SubjPostDone, ev); err != nil {
		p.Log.Warn("post.done not published", "campaign", ev.Campaign, "err", err)
	}
}

// compose builds the message text and shifts the entities (which point into
// Text) past the title line.
func compose(req publisherv1.PostRequest) (string, []tg.MessageEntity) {
	prefix := ""
	if req.Title != "" && req.Text != "" {
		prefix = req.Title + "\n\n"
	}
	text := prefix + req.Text
	if req.Text == "" {
		text = req.Title
	}
	shift := utf16Len(prefix)
	out := make([]tg.MessageEntity, 0, len(req.Entities))
	for _, e := range req.Entities {
		out = append(out, entity(e, shift))
	}
	return text, out
}

func entity(e sponsorv1.MessageEntity, shift int) tg.MessageEntity {
	return tg.MessageEntity{Type: e.Type, Offset: e.Offset + shift, Length: e.Length, URL: e.URL}
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func button(req publisherv1.PostRequest) *tg.InlineKeyboardMarkup {
	label := req.ButtonText
	if label == "" {
		label = defaultButton
	}
	return &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{{{Text: label, URL: req.Link}}}}
}

// Unpost deletes a posted ad. A message that is already gone counts as removed.
func (p *Publisher) Unpost(ctx context.Context, req publisherv1.UnpostRequest) (publisherv1.UnpostReply, error) {
	if err := req.Validate(); err != nil {
		return publisherv1.UnpostReply{}, errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())
	}
	_, err := retry(ctx, p, func() (struct{}, error) {
		return struct{}{}, p.TG.DeleteMessage(ctx, req.ChatID, int64(req.MessageID))
	})
	if err != nil && !alreadyGone(err) {
		return publisherv1.UnpostReply{}, telegramError("unpost", err)
	}
	reason := req.Reason
	if reason == "" {
		reason = "expired"
	}
	p.done(ctx, publisherv1.PostDone{Campaign: req.Campaign, ChatID: req.ChatID, MessageID: req.MessageID, Removed: true, Reason: reason})
	return publisherv1.UnpostReply{Removed: true}, nil
}
