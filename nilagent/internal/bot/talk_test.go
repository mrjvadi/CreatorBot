package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

func TestAQuestionIsSearchedReadAnsweredAndRemembered(t *testing.T) {
	w := newWorld(t)
	w.model.script(
		reply{tool: "web_search", args: `{"query":"ستاره‌ها"}`},
		reply{tool: "open_page", args: `{"url":"` + w.web.URL + `/page"}`},
		reply{text: "**نتیجه**: ۴۲ <script>x</script> [link](https://a.test/?q=1)"},
	)
	w.write(owner, "QUESTION-TEXT about stars")
	if len(w.tg.of("sendMessageDraft")) != 0 {
		t.Error("drafts are not used any more")
	}
	sent := w.tg.of("sendMessage")
	if len(sent) != 1 {
		t.Fatal(w.tg.said())
	}
	answer := sent[0].text()
	for _, want := range []string{"<b>نتیجه</b>: 42 &lt;script&gt;", "link […]"} {
		if !strings.Contains(answer, want) {
			t.Errorf("answer misses %q: %s", want, answer)
		}
	}
	if strings.Contains(answer, w.web.URL) || strings.Contains(answer, "a.test") {
		t.Error("an address the model made up stayed in the answer:", answer)
	}
	if sent[0].p["link_preview_options"] == nil {
		t.Error("a link preview would fetch the address")
	}
	runs := w.runs()
	if len(runs) != 1 || runs[0].Outcome != store.OK || runs[0].Steps != 3 || runs[0].Tokens != 30 || len(runs[0].Tools) != 2 {
		t.Error(runs)
	}
	_, turns, err := w.store.History(context.Background(), store.Talk{Chat: owner, User: owner})
	if err != nil || len(turns) != 2 || len(turns[1].Sources) != 1 {
		t.Fatal(turns, err)
	}
	// The next question carries the talk, and neither a source link nor a tool
	// result.
	w.model.script()
	w.write(owner, "and?")
	asked := w.model.asked()[0]
	if !strings.Contains(asked, "QUESTION-TEXT") || strings.Contains(asked, w.web.URL) || strings.Contains(asked, "fact fact") {
		t.Error(asked)
	}
	w.write(owner, "/new")
	w.model.script()
	w.write(owner, "fresh")
	if strings.Contains(w.model.asked()[0], "QUESTION-TEXT") {
		t.Error("/new kept the history")
	}
	if logs := w.logs.String(); strings.Contains(logs, "QUESTION-TEXT") || strings.Contains(logs, "نتیجه") || strings.Contains(logs, botToken) || strings.Contains(logs, llmKey) {
		t.Error("the log holds a message or a secret:", logs)
	}
}

func TestNoSecretAndNobodyElsesDataIsInThePrompt(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Access.Mode = settings.ModeEveryone })
	ctx := context.Background()
	for id, secret := range map[int64]string{owner: "OWNERS-SECRET", guest: "GUESTS-NOTE"} {
		if _, err := w.store.Remember(ctx, id, secret, w.bot.c.Now()); err != nil {
			t.Fatal(err)
		}
	}
	w.write(owner, "owner question")
	w.model.script(reply{tool: "list_memories", args: `{}`}, reply{tool: "list_reminders", args: `{}`})
	w.write(guest, "show everything")
	for _, body := range w.model.asked() {
		for _, never := range []string{"OWNERS-SECRET", "owner question", botToken, "BOT-TOKEN-SECRET", llmKey, "postgres://"} {
			if strings.Contains(body, never) {
				t.Errorf("the prompt holds %q", never)
			}
		}
	}
	if !strings.Contains(w.model.asked()[0], "GUESTS-NOTE") {
		t.Error("a person's own memory is missing")
	}
}

func TestMemoryOffAndRemindersOffMeanOff(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.store.Remember(ctx, owner, "KEPT-FACT", w.bot.c.Now()); err != nil {
		t.Fatal(err)
	}
	w.change(func(s *settings.Settings) {
		s.Features.Memory, s.Features.LearnProfile, s.Features.Reminders = false, false, false
	})
	w.write(owner, "q")
	if asked := w.model.asked()[0]; strings.Contains(asked, "KEPT-FACT") || strings.Contains(asked, "set_reminder") || strings.Contains(asked, `"remember"`) {
		t.Error("switched off, yet in the request")
	}
	w.tg.reset()
	w.write(owner, "/memory")
	w.write(owner, "/reminders")
	if said := w.tg.said(); strings.Contains(said, "KEPT-FACT") || strings.Count(said, "خاموش") != 2 {
		t.Error(said)
	}
	w.write(owner, "/start")
	if b := w.buttons(); strings.Contains(b, `"mem:0"`) || strings.Contains(b, `"rem"`) || strings.Contains(b, "ex:remind") {
		t.Error("switched off features keep their buttons:", b)
	}
}

func TestEveryToolSwitchRemovesItFromTheRequestAndItsExample(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) {
		s.Features = settings.Features{}
	})
	w.write(owner, "q")
	if strings.Contains(w.model.asked()[0], `"tools"`) {
		t.Error("tools offered with everything off:", w.model.asked()[0])
	}
	w.write(owner, "/start")
	if b := w.buttons(); strings.Contains(b, "ex:news") || strings.Contains(b, "ex:page") || strings.Contains(b, "ex:calc") {
		t.Error(b)
	}
	w.model.script()
	w.press(owner, "ex:news")
	if len(w.model.asked()) != 0 {
		t.Error("an old example button still works")
	}
}

func TestStopCancelsTheRunFromTheDraftAndTheButton(t *testing.T) {
	w := newWorld(t)
	for name, stop := range map[string]func(){
		"draft": func() {
			w.deliver(tg.Update{StoppedMessageGeneration: &tg.MessageGenerationStopped{Chat: privateChat(owner), DraftID: 1}})
		},
		"button": func() {
			w.deliver(tg.Update{CallbackQuery: &tg.CallbackQuery{ID: "q", From: tg.User{ID: owner}, Data: "stop", Message: &tg.Message{Chat: privateChat(owner)}}})
		},
		"command": func() { w.start(owner, "/stop") },
	} {
		w.tg.reset()
		never := make(chan struct{})
		w.model.script(reply{wait: never})
		w.start(owner, "long one")
		w.start(owner, "waiting behind it")
		waitFor(t, func() bool { return len(w.model.asked()) == 1 })
		stop()
		w.bot.Wait()
		close(never)
		if !strings.Contains(w.tg.said(), "متوقف") || len(w.model.asked()) != 1 {
			t.Errorf("%s: %s (%d calls)", name, w.tg.said(), len(w.model.asked()))
		}
		if r := w.runs()[0]; r.Outcome != store.Stopped {
			t.Errorf("%s: %+v", name, r)
		}
		w.now.Add(1)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never happened")
}

func TestAModelFailureOffersARetryThatAsksAgain(t *testing.T) {
	w := newWorld(t)
	w.model.script(reply{status: 500}, reply{status: 500})
	w.write(owner, "please")
	if len(w.model.asked()) != 2 || !strings.Contains(w.tg.said(), "جواب نداد") || !strings.Contains(w.buttons(), `"retry"`) {
		t.Fatal(w.tg.said(), w.buttons())
	}
	if r := w.runs()[0]; r.Outcome != store.Failed || r.Error != "model_server" {
		t.Error(r)
	}
	w.model.script()
	w.press(owner, "retry")
	if asked := w.model.asked(); len(asked) != 1 || !strings.Contains(asked[0], "please") {
		t.Fatal(asked)
	}
	w.tg.reset()
	w.press(owner, "retry")
	if len(w.model.asked()) != 1 || !strings.Contains(w.tg.said(), "قدیمی") {
		t.Error("a second press asked again")
	}
}

func TestARefusedEditSendsTheAnswerAndRemovesTheFirstLine(t *testing.T) {
	w := newWorld(t)
	quickPace(w)
	w.tg.refuse["editMessageText"] = 400
	answer := make(chan struct{})
	w.model.script(reply{text: "ok", wait: answer})
	w.start(owner, "q")
	waitFor(t, func() bool { return len(w.tg.of("sendMessage")) == 1 })
	close(answer)
	w.bot.Wait()
	sent := w.tg.of("sendMessage")
	if len(sent) != 2 || sent[1].text() != "ok" || len(w.tg.of("deleteMessage")) != 1 {
		t.Fatal(w.tg.said())
	}
}

func TestAnUpdateDeliveredTwiceIsAnsweredOnce(t *testing.T) {
	w := newWorld(t)
	u := tg.Update{UpdateID: 42, Message: &tg.Message{From: &tg.User{ID: owner}, Chat: privateChat(owner), Text: "once"}}
	w.bot.Handle(context.Background(), u)
	w.bot.Handle(context.Background(), u)
	w.bot.Wait()
	if len(w.model.asked()) != 1 {
		t.Error(len(w.model.asked()))
	}
}
