package bot

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/botbuttons"
	"github.com/mrjvadi/products/kit/bottext"

	"github.com/mrjvadi/nilagent/internal/lang"
	"github.com/mrjvadi/nilagent/internal/settings"
)

// recorder sees every fixed keyboard the tests make the bot build.
var recorder *botbuttons.Recorder

// seenKeys is the recorder where the bot expects an Arrangement.
type seenKeys struct{ *botbuttons.Recorder }

func (seenKeys) Press(context.Context, string, bottext.Values, func(string) error) error { return nil }

// TestMain holds the declared buttons (Buttons) against the built ones: a new
// button that is not declared fails, and after a whole run so does a declared
// one no test builds.
func TestMain(m *testing.M) {
	words, err := lang.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		recorder, err = botbuttons.NewRecorder(Buttons(words), botbuttons.Options{Catalogue: words})
	}
	if err != nil {
		fmt.Println("the declared buttons are wrong:", err)
		os.Exit(1)
	}
	code := m.Run()
	problems := recorder.Undeclared()
	if flag.Lookup("test.run").Value.String() == "" && code == 0 {
		problems = append(problems, recorder.Unbuilt()...)
	}
	for _, p := range problems {
		fmt.Println("buttons:", p)
		code = 1
	}
	os.Exit(code)
}

// The buttons that only show in a corner: the pages of a long memory, the
// confirmation before forgetting, and a group that has learned something.
func TestCornerButtons(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.write(owner, "/start")
	for _, fact := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		if _, err := w.store.Remember(ctx, owner, fact, w.bot.c.Now()); err != nil {
			t.Fatal(err)
		}
	}
	w.press(owner, "mem:0")
	w.press(owner, "mem:5")
	w.press(owner, "mclear")
	w.groupSay(tg.Message{MessageID: 1, Text: "/nil@NilAgent", From: &tg.User{ID: owner}})
	if err := w.store.SetAdapted(ctx, group, &settings.Adapted{Language: "fa", Tone: "casual", Length: "short"}); err != nil {
		t.Fatal(err)
	}
	w.groupSay(tg.Message{MessageID: 2, Text: "/nil@NilAgent", From: &tg.User{ID: owner}})
	w.groupPress(owner, "g:rq")
}
