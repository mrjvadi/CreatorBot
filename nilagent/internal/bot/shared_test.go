package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/baseprog"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/settings"
)

func sharing(t *testing.T) *world {
	w := newWorld(t)
	w.change(func(s *settings.Settings) {
		s.Features.SharedAnswers, s.Access.Mode, s.Access.DailyLimit = true, settings.ModeEveryone, 0
	})
	return w
}

const shared = "**پایتخت استرالیا کانبرا** است.\n:::more\nسیدنی بزرگ‌ترین شهر است.\n:::\n" +
	`:::keep {"minutes":1000000,"kind":"fact","topic":"capital of australia","keywords":["استرالیا","پایتخت"],"next":["جمعیت کانبرا چقدر است"]}`

func TestASharedAnswerHoldsNothingOfAnybody(t *testing.T) {
	w := sharing(t)
	ctx := context.Background()
	if _, err := w.store.Remember(ctx, owner, "SECRET-MEMORY", w.bot.c.Now()); err != nil {
		t.Fatal(err)
	}
	if err := w.store.Learn(ctx, owner, profile.Fact{Kind: "city", Value: "SECRET-FACT"}, w.bot.c.Now()); err != nil {
		t.Fatal(err)
	}
	w.model.script(reply{text: "ok"})
	w.write(owner, "my name is SECRET-TALK and remember it")
	w.model.script(reply{text: shared})
	said := w.heard(owner, "پایتخت استرالیا کجاست")
	body := w.model.asked()[0]
	for _, secret := range []string{"SECRET-MEMORY", "SECRET-FACT", "SECRET-TALK", "\"remember\"", "set_reminder"} {
		if strings.Contains(body, secret) {
			t.Errorf("a shared run was given %s", secret)
		}
	}
	if !strings.Contains(body, ":::keep") || strings.Contains(said, ":::") || strings.Contains(said, "سیدنی") {
		t.Error("the answer:", said)
	}
	// Another person, worded a little otherwise, gets it without the model.
	w.model.script()
	if got := w.heard(guest, "لطفا بگو پایتخت استرالیا کجاست"); !strings.Contains(got, "کانبرا") || len(w.model.asked()) != 0 {
		t.Error("asked again:", got, len(w.model.asked()))
	}
	entries, _, err := w.store.Entries(ctx, entryFilter(w))
	if err != nil || len(entries) != 1 || entries[0].Topic == "" || len(entries[0].Keywords) != 2 || entries[0].Hits != 1 ||
		entries[0].ExpiresAt.Sub(entries[0].CheckedAt) != 90*24*time.Hour {
		t.Fatalf("%+v %v", entries, err)
	}
	if kept, _ := json.Marshal(entries[0]); strings.Contains(string(kept), "SECRET") {
		t.Error("something private was kept")
	}
}

func TestTheButtonsWorkAfterARestartAndSayWhenTheyAreGone(t *testing.T) {
	w := sharing(t)
	w.model.script(reply{text: shared})
	w.write(owner, "پایتخت استرالیا کجاست")
	if got := w.buttons(); !strings.Contains(got, "more:1") || !strings.Contains(got, "nx:1:0") || strings.Contains(got, "fresh") {
		t.Fatal(got)
	}
	old := w.bot
	w.bot = New(old.c)
	w.bot.me = old.me
	w.tg.reset()
	w.model.script()
	w.press(guest+100, "more:1") // a stranger's own chat holds no such answer
	w.press(owner, "more:1")
	if said := w.tg.said(); !strings.Contains(said, "سیدنی") || len(w.model.asked()) != 0 || !strings.Contains(w.buttons(), "less:1") {
		t.Error(said, w.buttons())
	}
	w.tg.reset()
	w.press(owner, "less:1")
	if said := w.tg.said(); strings.Contains(said, "سیدنی") || !strings.Contains(said, "کانبرا") {
		t.Error(said)
	}
	w.now.Add(31 * 24 * 3600)
	if err := w.store.Prune(context.Background(), 30, w.bot.c.Now()); err != nil {
		t.Fatal(err)
	}
	w.tg.reset()
	w.press(owner, "more:1")
	answered := w.tg.of("answerCallbackQuery")
	if len(answered) != 1 || !strings.Contains(answered[0].text(), "کار نمی‌کنه") && !strings.Contains(answered[0].text(), "no longer") {
		t.Error(answered)
	}
}

func TestTenPeopleAskingAtOnceMakeOneRun(t *testing.T) {
	w := sharing(t)
	release := make(chan struct{})
	w.model.script(reply{text: shared, wait: release})
	for i := range int64(10) {
		w.start(500+i, "پایتخت استرالیا کجاست")
	}
	close(release)
	w.bot.Wait()
	answered := 0
	for _, c := range append(w.tg.of("sendMessage"), w.tg.of("editMessageText")...) {
		if strings.Contains(c.text(), "کانبرا") {
			answered++
		}
	}
	if len(w.model.asked()) != 1 || answered != 10 {
		t.Errorf("%d requests, %d answered", len(w.model.asked()), answered)
	}
}

// One piece of news in six wordings, a price for ten people and the schools
// five times: the requests each takes.
func TestWhatOneAnswerSaves(t *testing.T) {
	w := sharing(t)
	w.bot.c.Tools.Prices = &counted{}
	forward := func(from int64, text string) {
		w.deliver(tg.Update{Message: &tg.Message{MessageID: 40, From: &tg.User{ID: from, FirstName: "P"}, Chat: privateChat(from), Text: text,
			ForwardOrigin: &tg.ForwardOrigin{Type: "channel"}}})
		w.bot.Wait()
	}
	news := "وزیر اقتصاد اعلام کرد که دولت از ماه آینده یارانه کالاهای اساسی را برای سه دهک نخست پنجاه درصد افزایش می‌دهد و منابع آن تامین شده است"
	w.model.script(reply{tool: "web_search", args: `{"query":"یارانه"}`}, reply{tool: "open_page", args: `{"url":"1"}`},
		reply{text: "**درسته**، وزیر گفته.\n" + `:::keep {"minutes":120,"kind":"news","topic":"افزایش یارانه","keywords":["یارانه","وزیر اقتصاد"]}`})
	for i, text := range []string{news, "فوری | " + news, news + " @channel_name", news + " جزئیات بیشتر", strings.Replace(news, "اعلام کرد", "گفت", 1),
		"🔴 " + news + " https://t.me/x/1"} {
		forward(700+int64(i), text)
	}
	t.Logf("one news item in 6 wordings: %d requests", len(w.model.asked()))
	if len(w.model.asked()) != 3 {
		t.Errorf("%d requests for one news item", len(w.model.asked()))
	}
	// A new number is another story, which starts from the earlier answer.
	w.model.script(reply{text: "نه، گفته 70 درصد نیست."})
	forward(720, strings.Replace(news, "پنجاه", "70", 1))
	if body := w.model.asked(); len(body) != 1 || !strings.Contains(body[0], "an earlier answer about this story") || strings.Contains(body[0], w.web.URL) {
		t.Error("the earlier answer and its pages:", body)
	}
	w.model.script()
	for i := range int64(10) {
		w.write(800+i, "قیمت دلار چنده")
	}
	t.Logf("dollar price for 10 people: %d requests, %d reads", len(w.model.asked()), w.bot.c.Tools.Prices.(*counted).n)
	if len(w.model.asked()) != 0 || w.bot.c.Tools.Prices.(*counted).n != 1 {
		t.Error("the price took the model, or was read again")
	}
	w.model.script(reply{tool: "open_page", args: `{"url":"` + w.web.URL + `/page"}`},
		reply{text: "فردا **تعطیله**.\n" + `:::keep {"kind":"schedule","topic":"مدارس فردا","keywords":["مدارس","تهران"]}`})
	for i := range int64(5) {
		w.write(900+i, "مدارس تهران فردا تعطیل است")
	}
	t.Logf("schools tomorrow x5: %d requests", len(w.model.asked()))
	if len(w.model.asked()) != 2 {
		t.Errorf("%d requests for the schools", len(w.model.asked()))
	}
}

type counted struct{ n int }

func (c *counted) Toman(context.Context, string) (baseprog.Price, error) {
	c.n++
	return baseprog.Price{Value: 100_000, At: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}, nil
}

type broken struct{}

func (broken) Toman(context.Context, string) (baseprog.Price, error) {
	return baseprog.Price{}, errors.New("down")
}

func TestSourcesAreSentOnlyWhenAskedAndAWrongAnswerIsAskedAnew(t *testing.T) {
	w := sharing(t)
	answer := reply{text: "**بله**.\n" + `:::keep {"minutes":60,"kind":"news","topic":"t","keywords":["پل"]}`}
	w.model.script(reply{tool: "open_page", args: `{"url":"` + w.web.URL + `/page"}`}, answer)
	if said := w.heard(owner, "پل شهر ریخته است"); strings.Contains(said, w.web.URL) || strings.Contains(said, "Local page") {
		t.Fatal(said)
	}
	w.model.script()
	if said := w.heard(owner, "منبعش چیه؟"); !strings.Contains(said, `href="`+w.web.URL+`/page">Local page`) || len(w.model.asked()) != 0 {
		t.Fatal(said)
	}
	// Again at once from memory, with the time and the button; pressed at once
	// it only says how fresh it is.
	w.now.Add(60)
	if said := w.heard(guest, "پل شهر ریخته است"); !strings.Contains(said, "📰") || !strings.Contains(said, "09:00") || !strings.Contains(w.buttons(), "fresh:") {
		t.Fatal(said, w.buttons())
	}
	w.tg.reset()
	w.press(guest, "fresh:2")
	if got := w.tg.of("answerCallbackQuery"); len(got) != 1 || !strings.Contains(got[0].text(), "09:00") || len(w.model.asked()) != 0 {
		t.Fatal(got)
	}
	w.now.Add(600)
	w.model.script(reply{tool: "open_page", args: `{"url":"` + w.web.URL + `/page"}`}, answer)
	w.press(guest, "fresh:2")
	if len(w.model.asked()) != 2 {
		t.Error("not run anew:", len(w.model.asked()))
	}
	w.model.script(reply{text: "دوباره نگاه کردم"})
	w.write(guest, "اشتباهه")
	entries, _, err := w.store.Entries(context.Background(), entryFilter(w))
	if err != nil || len(entries) != 0 || len(w.model.asked()) == 0 {
		t.Error("the wrong entry stayed:", entries, err)
	}
}

func TestALongAnswerIsShortAndNoMarkIsEverSent(t *testing.T) {
	w := newWorld(t)
	long := strings.Repeat("یک جملهٔ بلند دربارهٔ چیزی که کسی نپرسیده است. ", 6)
	w.model.script(reply{text: long + "\n\n" + long + "\n\n" + long + "\n:::keep {\"minutes\":"})
	said := w.heard(owner, "یه چیزی بگو دربارهٔ ۱۲ سیاره")
	if len([]rune(said)) > 500 || strings.Contains(said, ":::") || !strings.Contains(w.buttons(), "more:") {
		t.Error(len([]rune(said)), said)
	}
	w.change(func(s *settings.Settings) { s.Features.MoreButton = false })
	w.model.script(reply{text: "a\n:::more\nb"})
	if said = w.heard(owner, "دوباره بگو"); strings.Contains(said, ":::") || !strings.Contains(said, "b") || strings.Contains(w.buttons(), "more:2") {
		t.Error(said, w.buttons())
	}
}

func TestATypedStopStopsTheRun(t *testing.T) {
	w := newWorld(t)
	release := make(chan struct{})
	defer close(release)
	w.model.script(reply{text: "late", wait: release})
	w.start(owner, "یه چیز طولانی بگو")
	waitFor(t, func() bool { return len(w.model.asked()) == 1 })
	w.start(owner, "بس کن")
	w.bot.Wait()
	if said := w.tg.said(); strings.Contains(said, "late") || !strings.Contains(said, "ولش کردم") {
		t.Error(said)
	}
}
