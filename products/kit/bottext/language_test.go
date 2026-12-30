package bottext

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mrjvadi/products/kit/lang"
)

const shopEN = `{"messages":{
 "text.welcome":"Hello <b>{first_name}</b>!","text.welcome.title":"Welcome","text.welcome.when":"On /start",
 "text.pay":"Send {amount} to <code>{card}</code>.","text.pay.title":"Payment","text.pay.when":"Before paying",
 "text.photo":"Your photo","text.photo.title":"Caption","text.photo.when":"Under a photo",
 "button.btn.buy":"Buy","button.btn.help":"Help","button.btn.paid":"I have paid","button.btn.back":"Back",
 "var.amount.label":"Amount","var.amount.sample":"$25","var.card.label":"Card number","var.card.sample":"6037-0000"}}`

func catalogue(t testing.TB) *lang.Bundle {
	t.Helper()
	// xx is a language that exists only as files.
	cat, err := lang.New(nil, fstest.MapFS{
		"en.json": {Data: []byte(shopEN)},
		"xx.json": {Data: []byte(`{"meta":{"code":"xx","name":"Xxish","dir":"ltr","locale":"en","calendar":"gregorian",
			"digits":"","group":",","decimal":".","complete":false},"messages":{"text.welcome":"Xx <b>{first_name}</b>"}}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestEveryLanguageOfADeclarationIsValid(t *testing.T) {
	if err := CheckLanguages(shop(), catalogue(t)); err != nil {
		t.Fatal(err)
	}
	broken, err := lang.New(nil, fstest.MapFS{"en.json": {Data: []byte(strings.Replace(shopEN, "Send {amount} to", "Send it to", 1))}})
	if err != nil {
		t.Fatal(err)
	}
	if CheckLanguages(shop(), broken) == nil {
		t.Fatal("a translation that loses a required value passes")
	}
	if CheckLanguages(shop(), lang.Kit()) == nil {
		t.Fatal("an untranslated declaration passes as complete")
	}
}

func TestEachLanguageHasItsOwnTextsAndEdits(t *testing.T) {
	store := NewMemStore(newClock().now)
	botLang := "fa"
	b := newBook(t, store, Options{Catalogue: catalogue(t), Language: func(context.Context) string { return botLang }})
	ctx := t.Context()
	name := Values{"first_name": "Sara"}
	// What was saved before there were languages is Persian.
	override(t, store, "welcome", "درود {first_name}")
	b.Forget()
	say := func(code string) string {
		t.Helper()
		r, err := b.Render(lang.With(ctx, code), "welcome", name)
		if err != nil {
			t.Fatal(err)
		}
		return r.HTML
	}
	if say("fa") != "درود Sara" || say("en") != "Hello <b>Sara</b>!" || say("xx") != "Xx <b>Sara</b>" || say("zz") != "درود Sara" {
		t.Fatal(say("fa"), say("en"), say("xx"), say("zz"))
	}
	override(t, store, "en:welcome", "Hey {first_name}")
	b.Forget()
	botLang = "en"
	r, err := b.Render(ctx, "welcome", name)
	if err != nil || r.HTML != "Hey Sara" || say("fa") != "درود Sara" {
		t.Fatal("a change of language keeps every edit", r.HTML, err)
	}
}

func TestAnOldKeyboardIsStillRecognised(t *testing.T) {
	store := NewMemStore(newClock().now)
	b := newBook(t, store, Options{Catalogue: catalogue(t)})
	override(t, store, "btn.buy", "فروشگاه")
	override(t, store, "en:btn.help", "Support")
	b.Forget()
	ctx := lang.With(t.Context(), "en")
	for _, pressed := range []string{"Buy", "فروشگاه", "خرید"} {
		if key, ok := b.Match(ctx, "welcome", pressed); !ok || key != "btn.buy" {
			t.Error(pressed, key, ok)
		}
	}
	for _, pressed := range []string{"Support", "Help", "راهنما"} {
		if !b.Is(ctx, "btn.help", pressed) {
			t.Error(pressed)
		}
	}
	if _, ok := b.Match(ctx, "welcome", "I have paid"); ok {
		t.Error("a button of another screen matched")
	}
	if label := b.ReplyKeyboard(ctx, "welcome").Keyboard[0][0].Text; label != "Buy" {
		t.Error("the keyboard is drawn in the user's language:", label)
	}
}

func TestTheAPITakesALanguage(t *testing.T) {
	store := NewMemStore(newClock().now)
	b := newBook(t, store, Options{Catalogue: catalogue(t)})
	mux := http.NewServeMux()
	var audited []AuditEntry
	if err := b.Routes(mux, Access{Can: func(*http.Request) bool { return true }, Actor: func(*http.Request) int64 { return 1 },
		Audit: func(_ context.Context, _ int64, e []AuditEntry) { audited = append(audited, e...) }}); err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	override(t, store, "photo", "عکس من")
	code, body := do("PUT", "/api/texts", `{"version":1,"lang":"en","changes":[{"key":"welcome","value":"Hey"}]}`)
	for _, want := range []string{`"lang":"en"`, `"bot_lang":"fa"`, `"value":"Hey"`, `"default":"Send {amount}`, `"elsewhere":{"fa":1}`} {
		if code != 200 || !strings.Contains(body, want) {
			t.Fatal(code, want, body)
		}
	}
	if len(audited) != 1 || audited[0].Key != "en:welcome" {
		t.Fatal(audited)
	}
	if _, body := do("GET", "/api/texts?lang=en&ui=en", ""); !strings.Contains(body, `"title":"Welcome"`) || !strings.Contains(body, `"label":"Amount"`) {
		t.Fatal(body)
	}
	if _, body := do("GET", "/api/texts", ""); !strings.Contains(body, `"elsewhere":{"en":1}`) || !strings.Contains(body, `"title":"خوش‌آمد"`) {
		t.Fatal("Persian is the bot's language and shows what only English has:", body)
	}
	if _, body := do("GET", "/api/texts/welcome/history?lang=en", ""); !strings.Contains(body, "Hey") {
		t.Fatal(body)
	}
	if _, body := do("GET", "/api/texts/welcome/history", ""); strings.Contains(body, "Hey") {
		t.Fatal("English history under Persian:", body)
	}
	if _, body := do("POST", "/api/texts/preview", `{"lang":"en","drafts":[{"key":"welcome","value":"Hi {first_name}"}],"preset":"long_name"}`); !strings.Contains(body, "Maximilian") {
		t.Fatal(body)
	}
	if code, _ := do("GET", "/api/texts?lang=zz", ""); code != http.StatusBadRequest {
		t.Fatal(code)
	}
	if code, _ := do("DELETE", "/api/texts/welcome?version=2&lang=en", ""); code != 200 {
		t.Fatal(code)
	}
	if s, _ := store.Load(t.Context()); len(s.Overrides) != 1 || s.Overrides["photo"].Value == nil {
		t.Fatal("resetting English touched Persian", s.Overrides)
	}
}

func TestAnOwnersTextSurvivesARewrittenDefaultByteForByte(t *testing.T) {
	store := NewMemStore(newClock().now)
	const theirs = "درود {first_name} 🌱 می شود 123"
	override(t, store, "welcome", theirs)
	reg := shop()
	reg.Texts[0].Default = "متن تازه {first_name}"
	b, err := New(reg, store, Options{Catalogue: catalogue(t)})
	if err != nil {
		t.Fatal(err)
	}
	if got := render(t, b, "welcome", Values{"first_name": "سارا"}).HTML; got != "درود سارا 🌱 می شود 123" {
		t.Fatalf("%q", got)
	}
}

func TestAKeyboardWithAFormerDefaultIsStillRecognised(t *testing.T) {
	cat, err := lang.New(nil, fstest.MapFS{"fa.json": {Data: []byte(`{"messages":{"button.btn.buy.was":"خرید قدیم\nخرید سرویس"}}`)}})
	if err != nil {
		t.Fatal(err)
	}
	b := newBook(t, NewMemStore(newClock().now), Options{Catalogue: cat})
	for _, pressed := range []string{"خرید قدیم", "خرید سرویس", "خرید"} {
		if key, ok := b.Match(t.Context(), "welcome", pressed); !ok || key != "btn.buy" {
			t.Error(pressed, key, ok)
		}
	}
}

func TestTheReviewNamesTheKeyAndTheLanguage(t *testing.T) {
	reg := shop()
	reg.Screens[1].Rows[1][0].Style = "danger"
	found := Review(reg, catalogue(t), "")
	var got []string
	for _, f := range found {
		if f.Key == "btn.paid" {
			got = append(got, f.Lang+" "+f.Rule)
		}
	}
	if !slices.Contains(got, "fa danger") || !slices.Contains(got, "en danger") {
		t.Fatal(found)
	}
	before := len(found)
	excused := Review(reg, catalogue(t), "fa btn.paid danger paying cannot be undone")
	if len(excused) != before-1 {
		t.Fatal(excused)
	}
}

func TestAProductWithoutCataloguesOffersPersianAlone(t *testing.T) {
	b := newBook(t, NewMemStore(newClock().now), Options{})
	mux := http.NewServeMux()
	if err := b.Routes(mux, Access{Can: func(*http.Request) bool { return true }, Actor: func(*http.Request) int64 { return 1 },
		Audit: func(context.Context, int64, []AuditEntry) {}}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{"/api/texts": 200, "/api/texts?lang=fa": 200, "/api/texts?lang=en": 400} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want || want == 200 && strings.Contains(w.Body.String(), `"code":"en"`) {
			t.Error(path, w.Code)
		}
	}
}
