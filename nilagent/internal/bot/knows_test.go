package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/baseprog"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

const techFact = `{"facts":[{"kind":"tech","value":"Rust","evidence":"I write Rust"}]}`

func (w *world) facts(user int64) []profile.Fact {
	f, err := w.store.Facts(context.Background(), user, w.bot.c.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	return f
}

func TestExplicitAnswerPreferencesPersistWithoutAProfileModelCall(t *testing.T) {
	w := newWorld(t)
	w.write(owner, "Please answer in English")
	if got := w.facts(owner); len(got) != 1 || got[0].Kind != profile.Language || got[0].Value != "en" {
		t.Fatal(got)
	}
	if len(w.model.sided("profile")) != 0 {
		t.Fatal("explicit preference used a model call")
	}
	w.write(owner, "Please keep your answers short")
	w.model.script()
	w.write(owner, "tell me about the ocean")
	if body := w.model.asked()[0]; !strings.Contains(body, "language: en") || !strings.Contains(body, "style: short") || !strings.Contains(body, "Answer in English.") || !strings.Contains(body, "Keep answers to a few sentences.") {
		t.Fatal("persistent preferences missing from prompt", body)
	}
	w.model.script()
	w.groupSay(tg.Message{MessageID: 3, From: &tg.User{ID: owner}, Text: "نیل فارسی جواب بده"})
	if body := w.model.asked()[0]; strings.Contains(body, "language: en") || strings.Contains(body, "style: short") {
		t.Fatal("private preferences reached a group", body)
	}
	w.press(owner, "learn:off")
	w.write(owner, "فارسی جواب بده")
	for _, f := range w.facts(owner) {
		if f.Kind == profile.Language && f.Value != "en" {
			t.Fatal("learned while paused", f)
		}
	}
}

func TestNilLearnsOnlyFromThePersonsOwnWordsInPrivate(t *testing.T) {
	w := newWorld(t)
	w.model.task("profile", techFact)
	w.write(owner, "I write Rust for a living")
	if f := w.facts(owner); len(f) != 1 || f[0].Value != "Rust" {
		t.Fatal(f)
	}
	if strings.Count(w.tg.said(), "/memory") != 1 {
		t.Error("told once how to stop it:", w.tg.said())
	}
	w.write(owner, "again, I write Rust")
	if strings.Count(w.tg.said(), "/memory") != 1 || w.facts(owner)[0].Weight < 1.5 {
		t.Error("told twice, or a topic does not grow")
	}
	w.model.script()
	w.write(owner, "and what do you think")
	if !strings.Contains(w.model.asked()[0], "tech: Rust") {
		t.Error("what was learned does not reach the prompt")
	}
	// A forward is not the person's own words.
	before := len(w.model.sided("profile"))
	w.deliver(tg.Update{Message: &tg.Message{MessageID: 9, From: &tg.User{ID: owner}, Chat: privateChat(owner),
		Text: "I write Rust, says the channel", ForwardOrigin: &tg.ForwardOrigin{Type: "user"}}})
	w.bot.Wait()
	// Nor is anything said in a group, where nothing personal is used either.
	w.model.script()
	w.groupSay(tg.Message{MessageID: 2, From: &tg.User{ID: owner}, Text: "نیل I write Rust"})
	if len(w.model.sided("profile")) != before {
		t.Error("learned from others' words or from a group")
	}
	if body := w.model.asked()[0]; strings.Contains(body, "tech: Rust") {
		t.Error("a group's prompt holds a person's profile")
	}
}

func TestLearningCanBePausedSwitchedOffAndErased(t *testing.T) {
	w := newWorld(t)
	w.model.task("profile", techFact)
	w.write(owner, "hello there friend")
	w.press(owner, "learn:off")
	w.write(owner, "I write Rust for a living")
	if len(w.facts(owner)) != 0 {
		t.Fatal("learned while paused")
	}
	w.press(owner, "learn:on")
	w.change(func(s *settings.Settings) { s.Features.LearnProfile = false })
	w.write(owner, "I write Rust for a living")
	if len(w.facts(owner)) != 0 {
		t.Fatal("learned while switched off")
	}
	w.change(func(s *settings.Settings) { s.Features.LearnProfile = true })
	w.write(owner, "I write Rust for a living")
	id := w.facts(owner)[0].ID
	w.press(owner, "fedit:"+itoa(id)+":0")
	w.write(owner, "http://evil.test")
	if w.facts(owner)[0].Value != "Rust" {
		t.Error("the correction went past the firewall")
	}
	w.press(owner, "fedit:"+itoa(id)+":0")
	w.write(owner, "Zig")
	if w.facts(owner)[0].Value != "Zig" {
		t.Error("not corrected", w.facts(owner))
	}
	// Someone else's button does nothing to it.
	w.change(func(s *settings.Settings) { s.Access.Mode = settings.ModeEveryone })
	w.press(guest, "fdel:"+itoa(id)+":0")
	if len(w.facts(owner)) != 1 {
		t.Error("another person deleted it")
	}
	w.press(owner, "fdel:"+itoa(id)+":0")
	w.write(owner, "I write Rust for a living")
	w.press(owner, "mclear!")
	if len(w.facts(owner)) != 0 {
		t.Error("delete all leaves facts")
	}
}

func TestAskingWhatNilKnowsShowsItInPrivateOnly(t *testing.T) {
	w := newWorld(t)
	w.model.task("profile", techFact)
	w.write(owner, "I write Rust for a living")
	w.tg.reset()
	w.model.script()
	w.groupSay(tg.Message{MessageID: 2, From: &tg.User{ID: owner}, Text: "نیل چی از من می‌دونی؟"})
	if said := w.tg.said(); strings.Contains(said, "Rust") || !strings.Contains(w.buttons(), "start=memory") || w.calledTimes() != 0 {
		t.Error(said, w.buttons())
	}
	w.tg.reset()
	w.write(owner, "/start memory")
	if !strings.Contains(w.tg.said(), "Rust") {
		t.Error(w.tg.said())
	}
}

func (w *world) seed(e bank.Entry) int64 {
	now := w.bot.c.Now()
	e.Key, e.LearnedAt, e.CheckedAt = bank.Key(e.Question), now, now
	if e.ExpiresAt.IsZero() {
		e.ExpiresAt = now.Add(time.Hour)
	}
	id, err := w.store.SaveEntry(context.Background(), e)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestAKnownQuestionIsAnsweredFromTheBankWithItsDateAndWithoutSources(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Features.SharedAnswers = true })
	w.seed(bank.Entry{Kind: "claim", Verdict: bank.False, Question: "the rivertown bridge collapsed", Answer: "BANKED-ANSWER", Lang: "en",
		Sources: []bank.Source{{URL: "https://a.test/x", Title: "Paper", Publisher: "a.test", Date: "2026-12-20"}}})
	w.write(owner, "the rivertown bridge collapsed")
	said := w.tg.said()
	if w.calledTimes() != 0 || !strings.Contains(said, "BANKED-ANSWER") || strings.Contains(said, "a.test/x") || !strings.Contains(said, "Checked on") {
		t.Fatal(w.calledTimes(), said)
	}
	if !strings.Contains(w.buttons(), "fresh:") {
		t.Error("no check-again button:", w.buttons())
	}
	if u, err := w.store.Usage(context.Background(), "2026-12-25"); err != nil || u.Answered != 1 {
		t.Error(u, err)
	}
	w.change(func(s *settings.Settings) { s.Features.Knowledge = false })
	w.write(owner, "the rivertown bridge collapsed")
	if w.calledTimes() != 1 {
		t.Error("switched off, yet answered from the bank")
	}
}

func TestACheckedClaimGoesToTheBankAndTheButtonChecksAgain(t *testing.T) {
	w := newWorld(t)
	line := strings.Repeat("fact ", 6)
	w.model.task("verdict", `{"verdict":"false","answer":"IT-IS-NOT","evidence":[{"source":1,"quote":"`+line+`"}]}`)
	w.model.script(reply{tool: "check_claim", args: `{"claim":"the moon is made of cheese"}`}, reply{text: "نادرست است"})
	w.write(owner, "is the moon made of cheese?")
	list, _, err := w.store.Entries(context.Background(), entryFilter(w))
	if err != nil || len(list) != 1 || list[0].Verdict != bank.Unproven {
		// One publisher is not enough to call it false.
		t.Fatal(list, err)
	}
	if !strings.Contains(w.buttons(), "fresh:") {
		t.Error(w.buttons(), w.tg.said())
	}
	w.now.Add(2 * 3600)
	w.model.task("verdict", `{"verdict":"opinion","answer":"SECOND-LOOK"}`)
	w.tg.reset()
	w.press(owner, "fresh:1")
	if !strings.Contains(w.tg.said(), "SECOND-LOOK") {
		t.Error(w.tg.said())
	}
}

type fakeNews []baseprog.Article

func (f fakeNews) News(context.Context, string, string, int) ([]baseprog.Article, error) {
	return f, nil
}

func TestTheDailyBriefGoesOnceToWhoAskedAndOnlyWithNews(t *testing.T) {
	w := newWorld(t)
	now := w.bot.c.Now()
	w.bot.c.Tools.News = fakeNews{{Title: "NEW <b>thing</b>", URL: "https://news.test/1", Publisher: "Paper", At: now.Add(-time.Hour)},
		{Title: "OLD", URL: "https://news.test/2", Publisher: "Paper", At: now.Add(-72 * time.Hour)}}
	w.write(owner, "/start")
	w.press(owner, "brief:8")
	w.tg.reset()
	w.bot.Brief(context.Background(), w.settings()) // 09:00
	w.bot.Brief(context.Background(), w.settings())
	said := w.tg.said()
	if len(w.tg.of("sendMessage")) != 1 || !strings.Contains(said, "NEW &lt;b&gt;") || strings.Contains(said, "OLD") {
		t.Fatal(said)
	}
	w.tg.reset()
	w.now.Add(24 * 3600)
	w.bot.Brief(context.Background(), w.settings())
	if len(w.tg.of("sendMessage")) != 0 {
		t.Error("sent with nothing new:", w.tg.said())
	}
	w.press(owner, "brief:off")
	w.now.Add(24 * 3600)
	w.bot.c.Tools.News = fakeNews{{Title: "X", URL: "https://news.test/3", At: w.bot.c.Now()}}
	w.tg.reset()
	w.bot.Brief(context.Background(), w.settings())
	w.change(func(s *settings.Settings) { s.Features.DailyBrief = false })
	w.press(owner, "brief:8")
	w.tg.reset()
	w.bot.Brief(context.Background(), w.settings())
	if len(w.tg.of("sendMessage")) != 0 {
		t.Error("off, yet sent")
	}
}

func TestTheBankIsKeptUpToDateAtNightWithinItsCalls(t *testing.T) {
	w := newWorld(t)
	w.now.Store(time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC).Unix())
	id := w.seed(bank.Entry{Kind: "claim", Verdict: bank.Unproven, Question: "the moon is made of cheese", Answer: "OLD", Lang: "en",
		ExpiresAt: w.bot.c.Now().Add(-time.Hour)})
	if err := w.store.Hit(context.Background(), id, "2026-12-25"); err != nil {
		t.Fatal(err)
	}
	w.model.task("verdict", `{"verdict":"opinion","answer":"NEW"}`)
	k := &bank.Keeper{Bank: w.bank, Store: w.store, Zone: time.UTC}
	ctx := context.Background()
	if err := k.Tick(ctx, 0); err != nil || len(w.model.sided("verdict")) != 0 {
		t.Fatal("no calls are allowed", err)
	}
	if err := k.Tick(ctx, 2); err != nil {
		t.Fatal(err)
	}
	e, err := w.store.Entry(ctx, id)
	if err != nil || e.Answer != "NEW" || len(e.History) != 1 || e.ChangedAt == nil {
		t.Fatal(e, err)
	}
	if u, err := w.store.Usage(ctx, "2026-12-25"); err != nil || u.Refreshed != 1 || u.Calls != 2 {
		t.Error(u, err)
	}
	w.now.Store(time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC).Unix())
	if err := k.Tick(ctx, 200); err != nil || len(w.model.sided("verdict")) != 1 {
		t.Error("refreshed in the day", err)
	}
}

func entryFilter(w *world) store.EntryFilter { return store.EntryFilter{Now: w.bot.c.Now(), Limit: 10} }
