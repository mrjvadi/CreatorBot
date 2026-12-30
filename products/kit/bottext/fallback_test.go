package bottext

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// The bot never falls silent.
func TestABrokenOwnerTextFallsBackToTheDefault(t *testing.T) {
	for name, src := range map[string]string{
		"unclosed tag": "<b>{amount} {card}", "unknown value": "{nope} {amount} {card}", "lost amount": "کارت {card}",
		"too long": "{amount}{card}" + strings.Repeat("x", 5000), "bad link": `<a href="javascript:1">{amount}{card}</a>`,
	} {
		t.Run(name, func(t *testing.T) {
			s := NewMemStore(time.Now)
			b := newBook(t, s, Options{})
			override(t, s, "pay", src)
			got := render(t, b, "pay", payValues())
			if got.Custom || got.HTML != "مبلغ 100 را به <code>6037</code> بریزید." {
				t.Fatalf("%+v", got)
			}
			if f, err := s.Failures(context.Background()); err != nil || f["pay"].Reason == "" {
				t.Fatalf("the owner is not told: %v %v", f, err)
			}
		})
	}
}

func TestATextThatRendersEmptyFallsBack(t *testing.T) {
	s := NewMemStore(time.Now)
	b := newBook(t, s, Options{})
	override(t, s, "welcome", "{username}")
	if got := render(t, b, "welcome", Values{"first_name": "a"}); got.Custom || got.HTML != "سلام <b>a</b>!" {
		t.Fatalf("%+v", got)
	}
}

func TestWhenTelegramRefusesTheOwnersTextTheDefaultIsSentOnce(t *testing.T) {
	s := NewMemStore(time.Now)
	b := newBook(t, s, Options{})
	override(t, s, "welcome", "متن من")
	refusal := &tg.APIError{Method: "sendMessage", Code: 400, Description: "Bad Request: can't parse entities: x"}
	var sent []string
	err := b.Send(context.Background(), "welcome", Values{"first_name": "a"}, func(h string) error {
		sent = append(sent, h)
		return refusal
	})
	if !errors.Is(err, refusal) || !slices.Equal(sent, []string{"متن من", "سلام <b>a</b>!"}) {
		t.Fatalf("%v %q", err, sent)
	}
	if f, ferr := s.Failures(context.Background()); ferr != nil || f["welcome"].Reason != ReasonRefused {
		t.Fatalf("%v %v", f, ferr)
	}
}

func TestOtherSendErrorsAreNotRetried(t *testing.T) {
	s := NewMemStore(time.Now)
	b := newBook(t, s, Options{})
	override(t, s, "welcome", "متن من")
	for _, failure := range []error{
		&tg.APIError{Code: 403, Description: "Forbidden: bot was blocked by the user"},
		&tg.APIError{Code: 400, Description: "Bad Request: chat not found"}, context.DeadlineExceeded,
	} {
		calls := 0
		_ = b.Send(context.Background(), "welcome", nil, func(string) error { calls++; return failure })
		if calls != 1 {
			t.Fatalf("%v: %d sends", failure, calls)
		}
	}
}

type brokenStore struct {
	*MemStore
	down bool
}

func (s *brokenStore) Load(ctx context.Context) (Snapshot, error) {
	if s.down {
		return Snapshot{}, errors.New("database down")
	}
	return s.MemStore.Load(ctx)
}

func TestAStoreOutageKeepsTheLastTexts(t *testing.T) {
	c := newClock()
	s := &brokenStore{MemStore: NewMemStore(c.now)}
	b := newBook(t, s, Options{Now: c.now})
	override(t, s, "welcome", "متن من")
	render(t, b, "welcome", nil)
	s.down = true
	c.add(time.Hour)
	if got := render(t, b, "welcome", nil); got.HTML != "متن من" {
		t.Fatalf("%+v", got)
	}
}
