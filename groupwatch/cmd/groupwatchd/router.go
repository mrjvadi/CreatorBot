package main

import (
	"context"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/publish"
	"github.com/mrjvadi/groupwatch/internal/watch"
)

// router sends each update to the part that handles it. Group messages go to
// the silent watcher; only private chats and buttons reach the publisher.
type router struct {
	w *watch.Watcher
	p *publish.Publisher
}

func (r router) handle(ctx context.Context, u tg.Update) error {
	switch {
	case u.MyChatMember != nil:
		return r.w.MyChatMember(ctx, u.MyChatMember)
	case u.ChatMember != nil:
		return r.w.ChatMember(ctx, u.ChatMember)
	case u.CallbackQuery != nil:
		return r.p.Callback(ctx, u.CallbackQuery)
	case u.Message != nil:
		return r.message(ctx, u.Message)
	}
	return nil
}

func (r router) message(ctx context.Context, m *tg.Message) error {
	if strings.EqualFold(m.Chat.Type, "private") {
		return r.p.Private(ctx, m)
	}
	return r.w.Message(ctx, m)
}
