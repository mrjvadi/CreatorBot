package bot

import (
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/requests"
)

func TestTheNameAloneAndAStickerAreLearnedOnce(t *testing.T) {
	w := remembering(t, map[string]lesson{"نیل": small("called"), "(sticker) 😂": small("laugh")})
	sticker := tg.Message{Chat: privateChat(owner), From: &tg.User{ID: owner}, MessageID: 41, Sticker: &tg.FileRef{FileID: "s", Emoji: "😂"}}
	for range 3 {
		w.tg.reset()
		m := sticker
		w.deliver(tg.Update{Message: &m})
		w.bot.Wait()
		if said := w.tg.said(); !strings.HasPrefix(said, "laugh") {
			t.Errorf("sticker: %q", said)
		}
		w.tg.reset()
		w.groupSay(tg.Message{MessageID: 42, Text: "نیل"})
		if said := w.tg.said(); !strings.HasPrefix(said, "called") {
			t.Errorf("name: %q", said)
		}
	}
	if w.asked() != 0 || w.lessons() != 2 {
		t.Errorf("%d answers, %d lessons", w.asked(), w.lessons())
	}
}

func TestAnAdministratorCanTellItToLeaveSomebodyAlone(t *testing.T) {
	w := remembering(t, map[string]lesson{"خیلی خری": rude("insult_animal")})
	w.heard(owner, "خیلی خری")
	insult := func() string {
		w.tg.reset()
		w.groupSay(tg.Message{MessageID: 50, Text: "نیل خیلی خری"})
		return w.tg.said()
	}
	if said := insult(); !strings.HasPrefix(said, "insult_animal") {
		t.Fatalf("in the group: %q", said)
	}
	theirs := &tg.Message{MessageID: 49, From: &tg.User{ID: guest}, Text: "x"}
	w.tg.member = "administrator"
	w.groupSay(tg.Message{MessageID: 51, From: &tg.User{ID: owner}, Text: "نیل با این کاری نداشته باش", ReplyToMessage: theirs})
	if said := insult(); said != "" {
		t.Errorf("left alone, yet: %q", said)
	}
	w.groupSay(tg.Message{MessageID: 52, From: &tg.User{ID: owner}, Text: "نیل ببخشش", ReplyToMessage: theirs})
	if said := insult(); !strings.HasPrefix(said, "insult_animal") {
		t.Errorf("forgiven, yet: %q", said)
	}
}

func TestAStandingRequestGoesBeforeMemory(t *testing.T) {
	w := remembering(t, map[string]lesson{"خوبی سلامتی": small("greeting")})
	w.heard(owner, "خوبی سلامتی")
	w.wish(requests.Request{User: guest, Kind: requests.Reply, Trigger: "خوبی سلامتی", Action: "MINE"})
	if said := w.heard(guest, "خوبی سلامتی"); said != "MINE" {
		t.Errorf("said %q", said)
	}
}
