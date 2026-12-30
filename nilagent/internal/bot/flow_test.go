package bot

import (
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/settings"
)

func quickPace(w *world) { w.bot.c.Hold, w.bot.c.Gap = time.Millisecond, time.Millisecond }

func (w *world) ask(from int64, id int64, text string) {
	w.deliver(tg.Update{Message: &tg.Message{MessageID: id, From: &tg.User{ID: from, FirstName: "P"}, Chat: privateChat(from), Text: text}})
}

func TestAShortLineRepliesFirstAndBecomesTheAnswer(t *testing.T) {
	w := newWorld(t)
	quickPace(w)
	w.change(func(s *settings.Settings) { s.Features.RichAnswers = true })
	search, answer := make(chan struct{}), make(chan struct{})
	w.model.script(reply{tool: "web_search", args: `{"query":"ستاره"}`, wait: search},
		reply{text: "**بله**.\n:::fold جزئیات\nx\n:::", wait: answer})
	w.ask(owner, 41, "درباره ستاره‌ها بگو")
	waitFor(t, func() bool { return len(w.tg.of("sendMessage")) == 1 })
	first := w.tg.of("sendMessage")[0]
	if !strings.HasSuffix(first.text(), "..") || strings.Contains(first.text(), "ستاره") || first.p["reply_parameters"] == nil || first.p["reply_markup"] != nil {
		t.Fatalf("first line: %+v", first.p)
	}
	close(search)
	waitFor(t, func() bool { return len(w.tg.of("editMessageText")) >= 1 })
	close(answer)
	w.bot.Wait()
	edits := w.tg.of("editMessageText")
	last := edits[len(edits)-1]
	for _, e := range edits {
		if e.p["message_id"] != edits[0].p["message_id"] {
			t.Error("more than one message was edited")
		}
	}
	if len(w.tg.of("sendMessage")) != 1 || len(w.tg.of("sendRichMessage")) != 0 || len(w.tg.of("deleteMessage")) != 0 ||
		!strings.Contains(last.text(), "<details><summary>جزئیات</summary>") || strings.Contains(last.text(), "منابع") {
		t.Fatalf("the answer: %s", last.text())
	}
}

func TestARefusedRichAnswerFallsBackOnce(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Features.RichAnswers = true })
	w.tg.refuse["sendRichMessage"] = 400
	w.model.script(reply{text: "a\n:::fold More\nb\n:::"})
	w.ask(owner, 7, "tell me")
	w.bot.Wait()
	sent := w.tg.of("sendMessage")
	if len(w.tg.of("sendRichMessage")) != 1 || len(sent) != 1 || !strings.Contains(sent[0].text(), "<blockquote expandable>") {
		t.Fatalf("fallback: %d rich, %s", len(w.tg.of("sendRichMessage")), w.tg.said())
	}
}

func TestASwitchedOffRichAnswerIsNotTried(t *testing.T) {
	w := newWorld(t)
	w.model.script(reply{text: "a"})
	w.ask(owner, 7, "tell me")
	w.bot.Wait()
	if len(w.tg.of("sendRichMessage")) != 0 || len(w.tg.of("sendMessage")) != 1 {
		t.Fatal(w.tg.said())
	}
}

func TestAFailureEndsInTheSameMessageAndAnothersStopDoesNothing(t *testing.T) {
	w := newWorld(t)
	quickPace(w)
	w.change(func(s *settings.Settings) { s.Access.Mode = settings.ModeEveryone })
	fail := make(chan struct{})
	w.model.script(reply{status: 400, wait: fail})
	w.ask(owner, 9, "a slow question")
	waitFor(t, func() bool { return len(w.tg.of("sendMessage")) == 1 })
	w.deliver(tg.Update{CallbackQuery: &tg.CallbackQuery{ID: "q", From: tg.User{ID: guest}, Data: "stop",
		Message: &tg.Message{Chat: privateChat(guest)}}})
	close(fail)
	w.bot.Wait()
	edits := w.tg.of("editMessageText")
	if len(w.tg.of("sendMessage")) != 1 || len(edits) != 1 || !strings.Contains(w.buttons(), `"retry"`) {
		t.Fatalf("%s %s", w.tg.said(), w.buttons())
	}
}
