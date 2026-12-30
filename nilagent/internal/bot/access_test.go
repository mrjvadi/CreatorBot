package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

func TestAStrangerGetsOneLineADayAndNoModelCall(t *testing.T) {
	w := newWorld(t)
	w.write(guest, "hello")
	w.write(guest, "/start")
	w.write(guest, "again")
	w.press(guest, "ex:news")
	if got := len(w.tg.of("sendMessage")); got != 1 {
		t.Fatalf("messages: %d: %s", got, w.tg.said())
	}
	if len(w.model.asked()) != 0 || len(w.runs()) != 0 {
		t.Error("a stranger reached the model")
	}
	w.now.Add(24 * 3600)
	w.write(guest, "hello")
	if got := len(w.tg.of("sendMessage")); got != 2 {
		t.Errorf("the next day: %d", got)
	}
}

func TestTheModesAndABlock(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	yes := true
	w.change(func(s *settings.Settings) { s.Access.Mode = settings.ModeList })
	if err := w.store.Set(ctx, guest, store.Change{Allowed: &yes}); err != nil {
		t.Fatal(err)
	}
	w.write(guest, "q")
	if len(w.model.asked()) != 1 {
		t.Fatal("a listed person is not answered")
	}
	if err := w.store.Set(ctx, guest, store.Change{Blocked: &yes}); err != nil {
		t.Fatal(err)
	}
	w.change(func(s *settings.Settings) { s.Access.Mode = settings.ModeEveryone })
	w.model.script()
	w.write(guest, "q")
	if len(w.model.asked()) != 0 {
		t.Error("a blocked person reached the model")
	}
	w.write(guest+1, "q")
	if len(w.model.asked()) != 1 {
		t.Error("everyone means everyone")
	}
}

func TestTheDailyLimitSparesAdmins(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Access.Mode, s.Access.DailyLimit = settings.ModeEveryone, 2 })
	for range 4 {
		w.write(guest, "q")
		w.write(owner, "q")
	}
	if got := len(w.model.asked()); got != 6 {
		t.Errorf("model calls: %d", got)
	}
	_, limited, err := w.store.Runs(context.Background(), store.Limited, 10, 0)
	if err != nil || limited != 2 || !strings.Contains(w.tg.said(), "(2 پیام)") {
		t.Error(limited, err, w.tg.said())
	}
}

func TestSwitchedOffOnlyAnAdminsStartSaysSo(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Active, s.Access.Mode = false, settings.ModeEveryone })
	w.write(guest, "/start")
	w.write(guest, "q")
	w.write(owner, "q")
	w.press(owner, "home")
	if len(w.tg.of("sendMessage")) != 0 {
		t.Fatal(w.tg.said())
	}
	w.write(owner, "/start")
	if !strings.Contains(w.tg.said(), "خاموش") || len(w.model.asked()) != 0 {
		t.Error(w.tg.said())
	}
}
