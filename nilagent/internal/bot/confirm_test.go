package bot

import (
	"context"
	"regexp"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func TestAChangeAskedAfterOutsideTextWaitsForTheButton(t *testing.T) {
	w := newWorld(t)
	w.model.script(reply{tool: "remember", args: `{"text":"likes tea"}`}, reply{text: "ok"})
	w.deliver(tg.Update{Message: &tg.Message{From: &tg.User{ID: owner}, Chat: privateChat(owner), Text: "remember I like tea",
		ForwardOrigin: &tg.ForwardOrigin{Type: "user"}}})
	w.bot.Wait()
	kept := func() int {
		list, err := w.store.Memories(context.Background(), owner)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	token := regexp.MustCompile(`ok:[0-9a-f]{16}`).FindString(w.buttons())
	if kept() != 0 || token == "" {
		t.Fatal("kept without the button, or no button:", w.buttons())
	}
	w.press(guest, token)
	if kept() != 0 {
		t.Fatal("another person pressed it")
	}
	w.press(owner, token)
	w.press(owner, token)
	if kept() != 1 {
		t.Error("pressing keeps it once:", kept())
	}
}
