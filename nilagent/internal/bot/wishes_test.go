package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func (w *world) remind() {
	w.bot.Remind(context.Background(), w.settings())
}

func (w *world) groupPress(from int64, data string) {
	w.deliver(tg.Update{CallbackQuery: &tg.CallbackQuery{ID: "q", From: tg.User{ID: from, FirstName: "Sam"}, Data: data,
		Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: group, Type: "supergroup", Title: "TITLE"}}}})
	w.bot.Wait()
}

func (w *world) restart() {
	old := w.bot
	w.bot = New(old.c)
	w.bot.me = old.me
}

func TestAWishForLaterIsNeverAnsweredNowAndSurvivesARestart(t *testing.T) {
	w := sharing(t)
	prices := &counted{}
	w.bot.c.Tools.Prices = prices
	w.groupSay(tg.Message{MessageID: 77, Text: "نیل میتونی یک ساعت دیگه قیمت دلار بدی؟"})
	if said := w.tg.said(); strings.Contains(said, "100,000") || !strings.Contains(said, "کجا") && !strings.Contains(said, "Where") ||
		len(w.model.asked()) != 0 || prices.n != 0 {
		t.Fatal(said)
	}
	if got := w.buttons(); !strings.Contains(got, "wh:1") || !strings.Contains(got, "wp:1") {
		t.Fatal(got)
	}
	// A stranger's press changes nothing.
	w.groupPress(guest+1, "wh:1")
	if got := w.tg.of("answerCallbackQuery"); len(got) != 1 || got[0].text() == "" {
		t.Fatal(got)
	}
	w.tg.reset()
	w.groupPress(guest, "wh:1")
	if !strings.Contains(w.buttons(), "wcancel:1") {
		t.Fatal(w.tg.said())
	}
	w.restart()
	w.tg.reset()
	w.remind()
	if w.tg.said() != "" {
		t.Fatal("sent before its time:", w.tg.said())
	}
	w.now.Add(3600)
	w.remind()
	sent := w.tg.of("sendMessage")
	if len(sent) != 1 || !strings.Contains(sent[0].text(), "100,000") || sent[0].p["reply_parameters"] == nil || len(w.model.asked()) != 0 {
		t.Fatal(w.tg.said())
	}
}

func TestAWishKeptForANeverStartedPrivateChatIsNotLost(t *testing.T) {
	w := sharing(t)
	w.bot.c.Tools.Prices = &counted{}
	w.tg.closed = map[string]bool{"7000000002": true}
	w.groupSay(tg.Message{MessageID: 77, Text: "نیل نیم ساعت دیگه قیمت دلار رو بگو"})
	w.tg.reset()
	w.groupPress(guest, "wp:1")
	edits := w.tg.of("editMessageText")
	if len(edits) != 1 || !strings.Contains(w.buttons(), "?start=w1") {
		t.Fatal(w.tg.said(), w.buttons())
	}
	// Somebody else's start takes nothing; the person's own moves it.
	w.tg.closed = nil
	w.tg.reset()
	w.write(owner, "/start w1")
	w.write(guest, "/start w1")
	w.now.Add(1800)
	w.tg.reset()
	w.remind()
	sent := w.tg.of("sendMessage")
	if len(sent) != 1 || sent[0].p["chat_id"].(interface{ String() string }).String() != "7000000002" {
		t.Fatal(sent)
	}
}

func TestNoPressKeepsItHereADeletedQuestionNamesThePersonAndADeadSourceIsSaid(t *testing.T) {
	w := sharing(t)
	w.bot.c.Tools.Prices = broken{}
	w.groupSay(tg.Message{MessageID: 77, Text: "نیل یک ساعت دیگه قیمت دلار رو بده"})
	w.now.Add(11 * 60)
	w.tg.reset()
	w.remind()
	if said := w.tg.said(); !strings.Contains(said, "همین‌جا") && !strings.Contains(said, "here") {
		t.Fatal(said)
	}
	w.tg.gone = map[string]bool{"77": true}
	w.now.Add(50 * 60)
	w.tg.reset()
	w.remind()
	if w.tg.said() != "" {
		t.Fatal("given up at once:", w.tg.said())
	}
	for range 11 {
		w.now.Add(61)
		w.remind()
	}
	said := w.tg.said()
	if !strings.Contains(said, `tg://user?id=7000000002`) || !strings.Contains(said, "نتونستم") && !strings.Contains(said, "could not") {
		t.Fatal(said)
	}
}

func TestInPrivateNothingIsAskedAndLaterIsAskedWithButtons(t *testing.T) {
	w := sharing(t)
	w.bot.c.Tools.Prices = &counted{}
	if said := w.heard(owner, "بعدا قیمت دلار رو بهم بگو"); !strings.Contains(w.buttons(), "wt:1:30") || strings.Contains(said, "100,000") {
		t.Fatal(said, w.buttons())
	}
	w.tg.reset()
	w.press(owner, "wt:1:30")
	if !strings.Contains(w.buttons(), "wcancel:1") {
		t.Fatal(w.tg.said())
	}
	w.press(owner, "wcancel:1")
	if list, err := w.store.Reminders(context.Background(), owner); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	// Every day: it comes again the next one.
	w.heard(owner, "هر روز صبح ساعت 9 قیمت دلار رو بفرست")
	for day := range 2 {
		w.now.Add(24 * 3600)
		w.tg.reset()
		w.remind()
		if !strings.Contains(w.tg.said(), "100,000") {
			t.Fatal("day", day, w.tg.said())
		}
	}
	if len(w.model.asked()) != 0 {
		t.Error("the model was asked")
	}
}
