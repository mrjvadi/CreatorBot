package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/prices"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

func reminderTools() []tool {
	on := private(func(f settings.Features) bool { return f.Reminders })
	return []tool{
		{define("set_reminder", "Send the user a message at a later time. when is local time as YYYY-MM-DD HH:MM, or RFC 3339. items: prices to look up at that time instead of saying text. daily: every day.",
			`{"type":"object","properties":{"when":{"type":"string"},"text":{"type":"string"},"items":{"type":"array","items":{"type":"string"}},"daily":{"type":"boolean"}},"required":["when","text"]}`),
			func(s *Session) bool { return s.who.Features.Reminders }, (*Session).setReminder},
		{define("list_reminders", "List the user's waiting reminders, with ids.", noParams), on, (*Session).reminders},
		{define("cancel_reminder", "Cancel a waiting reminder by its id.", idParams), on, (*Session).cancelReminder},
	}
}

const whenLayout = "2006-01-02 15:04"

func (s *Session) when(text string) (time.Time, error) {
	text = strings.TrimSpace(text)
	if t, err := time.Parse(time.RFC3339, text); err == nil {
		return t, nil
	}
	return time.ParseInLocation(whenLayout, text, s.box.Zone)
}

func (s *Session) setReminder(ctx context.Context, a args) (string, error) {
	text := strings.TrimSpace(a.Text)
	if text == "" || utf8.RuneCountInString(text) > 500 {
		return "", errText("a reminder has 1 to 500 characters")
	}
	due, err := s.when(a.When)
	if err != nil {
		return "", errText("when must look like " + whenLayout)
	}
	now := s.box.Now()
	if !due.After(now) || due.After(now.AddDate(1, 0, 0)) {
		return "", errText("when must be in the future, within a year; now is " + now.In(s.box.Zone).Format(whenLayout))
	}
	if s.held(Action{Kind: "remind", Text: text, Due: due}) {
		return "", needsButton
	}
	r := store.Reminder{User: s.who.User, Chat: s.who.Chat, Content: text, Due: due, Daily: a.Daily, Lang: s.who.Lang}
	if items := knownItems(a.Items); len(items) > 0 {
		raw, err := json.Marshal(map[string]any{"items": items})
		if err != nil {
			return "", err
		}
		r.Tool, r.Args = priceTool, string(raw)
	}
	// In a group the person says where, by a button.
	if !s.who.Private {
		r.Asking = "place"
	}
	id, err := s.box.Keep.AddReminder(ctx, r, now)
	if errors.Is(err, store.ErrFull) {
		return "", errText("too many reminders are waiting")
	}
	if err == nil {
		s.mu.Lock()
		s.wishes = append(s.wishes, id)
		s.mu.Unlock()
	}
	return fmt.Sprintf("reminder %d set for %s. The bot confirms it itself: add nothing about it.", id, due.In(s.box.Zone).Format(whenLayout)), err
}

// knownItems are those of the named prices there are.
func knownItems(items []string) []string {
	var out []string
	for _, id := range items {
		if _, ok := prices.Find(id); ok && len(out) < 8 {
			out = append(out, id)
		}
	}
	return out
}

func (s *Session) reminders(ctx context.Context, _ args) (string, error) {
	list, err := s.box.Keep.Reminders(ctx, s.who.User)
	if err != nil || len(list) == 0 {
		return "no reminder is waiting", err
	}
	var b strings.Builder
	for _, r := range list {
		fmt.Fprintf(&b, "%d: %s, %s\n", r.ID, r.Due.In(s.box.Zone).Format(whenLayout), r.Content)
	}
	return b.String(), nil
}

func (s *Session) cancelReminder(ctx context.Context, a args) (string, error) {
	if s.held(Action{Kind: "cancel", ID: a.ID}) {
		return "", needsButton
	}
	err := s.box.Keep.CancelReminder(ctx, s.who.User, a.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", errText("there is no waiting reminder with that id")
	}
	return "cancelled", err
}
