package botbuttons

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/bottext"
)

func testSet() Set {
	return Set{Screens: []Screen{
		S("home", "Menu", "m:home",
			Row(B("balance", "Balance", "m:bal"), B("topup", "Top up", "m:topup").Styled("primary")),
			Row(Rows("item", "item")),
			Row(Link("ads", "Ads"), B("help", "Help", "help"))),
		S("confirm", "Confirm", "",
			Row(B("pay", "Pay {} now", "ok:*").Locked(Pay)),
			Row(B("cancel", "Cancel", "*").Locked(Flow))),
	}}
}

func press(text, data string) tg.InlineKeyboardButton {
	return tg.InlineKeyboardButton{Text: text, CallbackData: data}
}

func home() [][]tg.InlineKeyboardButton {
	return [][]tg.InlineKeyboardButton{
		{press("Balance", "m:bal"), press("Top up", "m:topup")},
		{press("row one", "i:1")}, {press("row two", "i:2")},
		{{Text: "Ads", URL: "https://t.me/ads"}, press("Help", "help")},
	}
}

func drawn(rows [][]tg.InlineKeyboardButton) string {
	var out []string
	for _, row := range rows {
		var line []string
		for _, b := range row {
			line = append(line, b.Text+"="+b.CallbackData+b.URL)
		}
		out = append(out, strings.Join(line, " "))
	}
	return strings.Join(out, " | ")
}

func over(version int64, values map[string]string) *pbotv1.Arrangement {
	a := &pbotv1.Arrangement{Version: version, Overrides: map[string]pbotv1.ButtonOverride{}}
	for k, v := range values {
		a.Overrides[k] = pbotv1.ButtonOverride{Value: &v}
	}
	return a
}

func layout(rows [][]string, off ...string) string {
	b, _ := json.Marshal(bottext.Layout{Rows: rows, Off: off})
	return string(b)
}

func applier(t *testing.T, now **pbotv1.Arrangement, own bool) *Applier {
	t.Helper()
	a, err := New(testSet(), func() *pbotv1.Arrangement { return *now },
		Options{OwnButtons: func(context.Context) bool { return own }})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestNothingArrangedKeepsTheKeyboard(t *testing.T) {
	var now *pbotv1.Arrangement
	a := applier(t, &now, true)
	if got, want := drawn(a.Arrange(t.Context(), "home", home())), drawn(home()); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestArrangement(t *testing.T) {
	var now *pbotv1.Arrangement
	a := applier(t, &now, true)
	a.Arrange(t.Context(), "home", home())
	now = over(1, map[string]string{
		"balance":      "My money",
		"~style.help":  "danger",
		"~layout.home": layout([][]string{{"help", "balance"}, {"@data"}, {"~abcd"}, {"ads"}}, "topup"),
		"~own.abcd":    `{"kind":"link","url":"https://example.com/x"}`,
		"~label.abcd":  "Site",
	})
	got := a.Arrange(t.Context(), "home", home())
	want := "Help=help My money=m:bal | row one=i:1 | row two=i:2 | Site=https://example.com/x | Ads=https://t.me/ads"
	if drawn(got) != want {
		t.Fatalf("got  %s\nwant %s", drawn(got), want)
	}
	if got[0][0].Style != "danger" {
		t.Errorf("style %q", got[0][0].Style)
	}
}

// A locked button stays, and its label keeps the amount.
func TestLockedAndValues(t *testing.T) {
	var now *pbotv1.Arrangement
	a := applier(t, &now, true)
	now = over(1, map[string]string{"pay": "Send {}!", "~layout.confirm": layout([][]string{{"cancel"}}, "pay")})
	rows := [][]tg.InlineKeyboardButton{{press("Pay 5 TON now", "ok:abc")}, {press("Cancel", "m:home")}}
	if got := drawn(a.Arrange(t.Context(), "confirm", rows)); got != "Cancel=m:home | Send 5 TON!=ok:abc" {
		t.Fatalf("got %s", got)
	}
	now = over(2, map[string]string{"pay": "Send"})
	if got := drawn(a.Arrange(t.Context(), "confirm", rows)); got != "Send 5 TON=ok:abc | Cancel=m:home" {
		t.Fatalf("a label without {} must still carry the amount: %s", got)
	}
}

func TestBadArrangementFallsBack(t *testing.T) {
	var now *pbotv1.Arrangement
	a := applier(t, &now, true)
	now = over(1, map[string]string{"~layout.home": "{broken", "balance": "a\nb"})
	if got := drawn(a.Arrange(t.Context(), "home", home())); got != drawn(home()) {
		t.Fatalf("got %s", got)
	}
	// Everything taken off: the built keyboard goes out, nobody is stranded.
	now = over(2, map[string]string{"~layout.confirm": layout(nil)})
	rows := [][]tg.InlineKeyboardButton{{press("Other", "zz")}}
	if got := a.Arrange(t.Context(), "nothing", rows); drawn(got) != "Other=zz" {
		t.Fatalf("got %s", drawn(got))
	}
}

func TestOwnButtons(t *testing.T) {
	var now *pbotv1.Arrangement
	a := applier(t, &now, true)
	values := map[string]string{
		"~layout.confirm": layout([][]string{{"pay"}, {"~scrn", "~text"}, {"cancel"}}),
		"~own.scrn":       `{"kind":"screen","screen":"home"}`, "~label.scrn": "Menu",
		"~own.text": `{"kind":"text"}`, "~label.text": "News", "~text.text": "<b>hello</b> {first_name}",
	}
	now = over(1, values)
	rows := [][]tg.InlineKeyboardButton{{press("Pay 1 now", "ok:a")}, {press("Cancel", "x")}}
	got := a.Arrange(t.Context(), "confirm", rows)
	// A screen button is that screen's own press; a message button is "cb:".
	if drawn(got) != "Pay 1 now=ok:a | Menu=m:home News=cb:text | Cancel=x" {
		t.Fatalf("got %s", drawn(got))
	}
	var sent string
	err := a.Press(t.Context(), "cb:text", bottext.Values{"first_name": "Sara"}, func(h string) error { sent = h; return nil })
	if err != nil || !strings.Contains(sent, "<b>hello</b> Sara") {
		t.Fatalf("sent %q, %v", sent, err)
	}
	if err := a.Press(t.Context(), "cb:none", nil, func(string) error { return nil }); !errors.Is(err, ErrNoButton) {
		t.Fatal(err)
	}
	off := applier(t, &now, false)
	if got := drawn(off.Arrange(t.Context(), "confirm", rows)); strings.Contains(got, "Menu") || strings.Contains(got, "News") {
		t.Fatalf("switched off, still sent: %s", got)
	}
}

func TestDeclarationTravels(t *testing.T) {
	s, err := Parse(testSet().Marshal())
	if err != nil || fmt.Sprint(s) != fmt.Sprint(testSet()) {
		t.Fatal(err, s)
	}
	if err := testSet().Registry().Check(); err != nil {
		t.Fatal(err)
	}
}
