package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

const idParams = `{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`

// Memory goes into every later prompt, so outside text never writes it by
// itself: see held.

func memoryTools() []tool {
	on := private(func(f settings.Features) bool { return f.Memory })
	return []tool{
		{define("remember", "Keep a fact about the user, when they ask or clearly want it. How to behave is keep_request, not this.",
			`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`), on, (*Session).remember},
		{define("forget", "Delete one memory by its id.", idParams), on, (*Session).forget},
		{define("list_memories", "List what is remembered about the user, with ids.", noParams), on, (*Session).memories},
	}
}

func (s *Session) remember(ctx context.Context, a args) (string, error) {
	text := strings.TrimSpace(a.Text)
	if text == "" || utf8.RuneCountInString(text) > 500 {
		return "", errText("a memory has 1 to 500 characters")
	}
	if s.wished() {
		return "", errText("this is already kept as a standing request; do not store it twice")
	}
	if s.held(Action{Kind: "remember", Text: text}) {
		return "", needsButton
	}
	id, err := s.box.Keep.Remember(ctx, s.who.User, text, s.box.Now())
	if errors.Is(err, store.ErrFull) {
		return "", errText("the memory is full; delete something first")
	}
	return fmt.Sprintf("remembered with id %d", id), err
}

func (s *Session) forget(ctx context.Context, a args) (string, error) {
	if a.ID <= 0 {
		return "", errText("id is required")
	}
	if s.held(Action{Kind: "forget", ID: a.ID}) {
		return "", needsButton
	}
	err := s.box.Keep.ForgetMemory(ctx, s.who.User, a.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", errText("there is no memory with that id")
	}
	return "forgotten", err
}

func (s *Session) memories(ctx context.Context, _ args) (string, error) {
	list, err := s.box.Keep.Memories(ctx, s.who.User)
	if err != nil || len(list) == 0 {
		return "nothing is remembered", err
	}
	var b strings.Builder
	for _, m := range list {
		fmt.Fprintf(&b, "%d: %s\n", m.ID, m.Content)
	}
	return b.String(), nil
}
