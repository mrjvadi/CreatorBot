package notify_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/notify"
)

type fake struct {
	to   int64
	text string
	err  error
}

func (f *fake) SendMessage(_ context.Context, chatID int64, text string, kb *tg.InlineKeyboardMarkup) (tg.Message, error) {
	f.to, f.text = chatID, text
	return tg.Message{}, f.err
}

func TestANoticeGoesToThePersonInPrivate(t *testing.T) {
	f := &fake{}
	notify.New(f, nil).Notify(t.Context(), 42, "hi")
	if f.to != 42 || f.text != "hi" {
		t.Fatal(f)
	}
}

func TestAPersonWhoBlockedTheBotIsNotAnError(t *testing.T) {
	f := &fake{err: errors.New("blocked")}
	notify.New(f, nil).Notify(t.Context(), 42, "hi") // must return, not panic
}
