package bottext

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// menu is a shop with a screen whose buttons an owner can arrange.
func menu() Registry {
	btn := func(key, label string) Button { return Button{Key: key, Default: label} }
	back := Button{Key: "nav.back", Default: "بازگشت", To: BackScreen, Fixed: true, Why: LockBack}
	return Registry{
		Start: "home", Globals: UserVars(),
		Texts: []Text{
			{Key: "home", Group: "g", Title: "خانه", When: "start", Default: "سلام"},
			{Key: "help", Group: "g", Title: "راهنما", When: "help", Default: "راهنما"},
		},
		Screens: []Screen{
			{ID: "home", Text: "home", Target: "منوی اصلی", Rows: [][]Button{
				{btn("menu.buy", "خرید")},
				{btn("menu.services", "سرویس‌ها"), btn("menu.wallet", "کیف پول")},
			}},
			{ID: "help", Text: "help", Target: "راهنما", Rows: [][]Button{
				{{Key: "row", Default: "نمونه", Data: true}}, {btn("menu.buy", "خرید")}, {back},
			}},
			{ID: "keys", Text: "home", Reply: true, Rows: [][]Button{{btn("menu.wallet", "کیف پول")}}},
		},
	}
}

func menuPanel(t *testing.T, o Options) (*panel, *Book) {
	t.Helper()
	c := newClock()
	o.Now = c.now
	p := &panel{t: t, mux: http.NewServeMux(), store: NewMemStore(c.now), clock: c, allow: true}
	b, err := New(menu(), p.store, o)
	if err != nil {
		t.Fatal(err)
	}
	err = b.Routes(p.mux, Access{
		Can:   func(*http.Request) bool { return true },
		Actor: func(*http.Request) int64 { return 7 },
		Audit: func(_ context.Context, _ int64, e []AuditEntry) { p.audit = append(p.audit, e...) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, b
}

// put saves changes (key, value pairs) through the API at the stored version.
func (p *panel) put(want int, pairs ...string) string {
	p.t.Helper()
	s, _ := p.store.Load(context.Background())
	changes := []map[string]any{}
	for i := 0; i+1 < len(pairs); i += 2 {
		c := map[string]any{"key": pairs[i]}
		if pairs[i+1] != "" {
			c["value"] = pairs[i+1]
		}
		changes = append(changes, c)
	}
	body, _ := json.Marshal(map[string]any{"version": s.Version, "changes": changes})
	return string(p.call("PUT", "/api/texts", string(body), want))
}

func lay(off []string, rows ...[]string) string { return *encode(Layout{Rows: rows, Off: off}) }
func r(items ...string) []string                { return items }

func product(b Button) tg.InlineKeyboardButton { return tg.InlineKeyboardButton{CallbackData: b.Key} }

// drawn is a keyboard as "label=action" rows.
func drawn(kb *tg.InlineKeyboardMarkup) string {
	if kb == nil {
		return ""
	}
	var rows []string
	for _, row := range kb.InlineKeyboard {
		var line []string
		for _, k := range row {
			line = append(line, k.Text+"="+k.CallbackData+k.URL)
		}
		rows = append(rows, strings.Join(line, " "))
	}
	return strings.Join(rows, " / ")
}

func screenOf(b *Book, id string) string { return drawn(b.Inline(context.Background(), id, product)) }

const (
	linkDef = `{"kind":"link","url":"https://example.com/a"}`
	textDef = `{"kind":"text"}`
)

func TestMovingRemovingAndAddingReachTheKeyboard(t *testing.T) {
	p, b := menuPanel(t, Options{})
	p.put(200, "~own.site1", linkDef, "~label.site1", "سایت",
		"~layout.home", lay(r("menu.services"), r("menu.wallet", "~site1"), r("menu.buy")))
	want := "کیف پول=menu.wallet سایت=https://example.com/a / خرید=menu.buy"
	if got := screenOf(b, "home"); got != want {
		t.Fatalf("%q", got)
	}
	p.put(200, "~layout.home", "")
	if got := screenOf(b, "home"); got != "خرید=menu.buy / سرویس‌ها=menu.services کیف پول=menu.wallet" {
		t.Fatalf("reset: %q", got)
	}
}

func TestALockedButtonCannotBeTakenOffByTheAPI(t *testing.T) {
	p, b := menuPanel(t, Options{})
	for _, value := range []string{
		lay(r("nav.back"), r("@data"), r("menu.buy")),
		lay(nil, r("@data"), r("menu.buy")),
	} {
		if got := p.put(400, "~layout.help", value); !strings.Contains(got, CodeFixed) {
			t.Fatal(got)
		}
	}
	// A stored one that says so anyway is not obeyed.
	override(t, p.store, "~layout.help", lay(r("nav.back"), r("@data")))
	b.Forget()
	if got := screenOf(b, "help"); !strings.Contains(got, "بازگشت") {
		t.Fatal(got)
	}
}

func TestANewDeclaredButtonAppearsBeforeTheWayBack(t *testing.T) {
	p, b := menuPanel(t, Options{})
	// As if the layout was saved before menu.buy existed on this screen.
	override(t, p.store, "~layout.help", lay(nil, r("@data"), r("nav.back"), r("gone.button")))
	b.Forget()
	if got := screenOf(b, "help"); got != "نمونه=row / خرید=menu.buy / بازگشت=nav.back" {
		t.Fatalf("%q", got)
	}
}

func TestAnUnreadableLayoutFallsBackAndIsRecorded(t *testing.T) {
	p, b := menuPanel(t, Options{})
	override(t, p.store, "~layout.home", "{not json")
	b.Forget()
	if got := screenOf(b, "home"); !strings.HasPrefix(got, "خرید=menu.buy /") {
		t.Fatal(got)
	}
	f, _ := p.store.Failures(context.Background())
	if f["~layout.home"].Reason != ReasonInvalid {
		t.Fatal(f)
	}
}

func TestTelegramLimitsAndUnsafeButtonsAreRefused(t *testing.T) {
	p, _ := menuPanel(t, Options{})
	many := r("menu.buy", "menu.services", "menu.wallet")
	changes := []string{}
	for i := range 6 {
		id := "own" + string(rune('a'+i))
		changes = append(changes, "~own."+id, linkDef, "~label."+id, "b"+id)
		many = append(many, "~"+id)
	}
	if got := p.put(400, append(changes, "~layout.home", lay(nil, many))...); !strings.Contains(got, CodeRowFull) {
		t.Fatal(got)
	}
	for code, pairs := range map[string][]string{
		CodeBadLink:       {"~own.abcd", `{"kind":"link","url":"javascript:alert(1)"}`},
		CodeBadTarget:     {"~own.abcd", `{"kind":"screen","screen":"keys"}`},
		CodeLabel:         {"~own.abcd", linkDef, "~label.abcd", "/start"},
		CodeDuplicate:     {"~own.abcd", linkDef, "~label.abcd", "خرید", "~layout.home", lay(nil, r("menu.buy", "~abcd"), r("menu.services", "menu.wallet"))},
		CodeReplyLink:     {"~own.abcd", linkDef, "~label.abcd", "x", "~layout.keys", lay(nil, r("menu.wallet", "~abcd"))},
		CodeEmptyKeyboard: {"~layout.keys", lay(r("menu.wallet"))},
		CodeBadLayout:     {"~layout.home", lay(nil, r("menu.buy", "menu.buy"))},
		CodeUnknownVar:    {"~own.abcd", textDef, "~text.abcd", "{secret}"},
		CodeUnclosed:      {"~own.abcd", textDef, "~text.abcd", "<b>x"},
		CodeEmpty:         {"~own.abcd", textDef, "~label.abcd", "x", "~layout.home", lay(nil, r("menu.buy", "~abcd"))},
	} {
		if got := p.put(400, pairs...); !strings.Contains(got, `"`+code+`"`) {
			t.Errorf("%s: %s", code, got)
		}
	}
	p.put(400, "~own.abcd", "") // never erased
}

func TestASaveOfAStaleVersionIsRefused(t *testing.T) {
	p, _ := menuPanel(t, Options{})
	p.put(200, "~layout.home", lay(r("menu.services"), r("menu.wallet"), r("menu.buy")))
	body, _ := json.Marshal(map[string]any{"version": 0, "changes": []map[string]any{{"key": "~layout.home"}}})
	p.call("PUT", "/api/texts", string(body), http.StatusConflict)
}

func TestAnOwnButtonAnswersEvenAfterItIsMovedOrRemoved(t *testing.T) {
	on := true
	p, b := menuPanel(t, Options{OwnButtons: func(context.Context) bool { return on }})
	p.put(200, "~own.info", textDef, "~label.info", "قوانین", "~text.info", "<b>{first_name}</b>",
		"~own.goto1", `{"kind":"screen","screen":"help"}`, "~label.goto1", "کمک",
		"~layout.home", lay(nil, r("~info", "~goto1"), r("menu.buy"), r("menu.services", "menu.wallet")))
	if got := screenOf(b, "home"); !strings.HasPrefix(got, "قوانین=cb:info کمک=cb:goto1 /") {
		t.Fatal(got)
	}
	p.put(200, "~own.info", `{"kind":"text","removed":true}`, "~layout.home", lay(nil, r("~goto1"), r("menu.buy"), r("menu.services", "menu.wallet")))
	if got := screenOf(b, "home"); strings.Contains(got, "cb:info") {
		t.Fatal(got)
	}
	ctx := context.Background()
	if a, ok := b.Own(ctx, "cb:info"); !ok || a.Kind != OwnText {
		t.Fatal("an old message no longer answers")
	}
	var sent string
	if err := b.SendOwn(ctx, "info", Values{"first_name": "<Ali>"}, func(html string) error { sent = html; return nil }); err != nil || sent != "<b>&lt;Ali&gt;</b>" {
		t.Fatal(sent, err)
	}
	if a, ok := b.OwnPressed(ctx, "کمک"); !ok || a.Screen != "help" {
		t.Fatal("not matched by its label")
	}
	on = false
	if got := screenOf(b, "home"); strings.Contains(got, "cb:") {
		t.Fatal("sent while switched off:", got)
	}
	if _, ok := b.Own(ctx, "cb:goto1"); ok {
		t.Fatal("answered while switched off")
	}
}

func TestAnotherInstancesButtonCannotBeReached(t *testing.T) {
	p, _ := menuPanel(t, Options{})
	p.put(200, "~own.mine1", linkDef, "~label.mine1", "x")
	_, other := menuPanel(t, Options{})
	ctx := context.Background()
	if _, ok := other.Own(ctx, "cb:mine1"); ok {
		t.Fatal("another store's button answered")
	}
	if _, ok := other.Own(ctx, "cb:../x"); ok {
		t.Fatal("a bad id answered")
	}
}

func TestLabelsAreOfTheLanguageAndTheLayoutOfAll(t *testing.T) {
	p, b := menuPanel(t, Options{})
	p.put(200, "~own.site1", linkDef, "~label.site1", "سایت", "~layout.home", lay(nil, r("~site1"), r("menu.buy"), r("menu.services", "menu.wallet")))
	if got := b.Rows(context.Background(), "home")[0][0].Default; got != "سایت" {
		t.Fatal(got)
	}
	s, _ := p.store.Load(context.Background())
	if _, ok := s.Overrides["~layout.home"]; !ok {
		t.Fatal("layout not under its bare key")
	}
}

func TestAHandBuiltKeyboardTakesTheArrangement(t *testing.T) {
	p, b := menuPanel(t, Options{})
	slot := func(key, label, data string) Slot {
		return Slot{Key: key, Button: tg.InlineKeyboardButton{Text: label, CallbackData: data}}
	}
	build := func() string {
		k := NewKeyboard("help").Row(slot("", "آلمان", "l1")).Row(slot("", "هلند", "l2")).
			Row(slot("menu.buy", "خرید", "buy")).Row(slot("nav.back", "بازگشت", "back"))
		return drawn(b.Markup(context.Background(), k))
	}
	if got := build(); got != "آلمان=l1 / هلند=l2 / خرید=buy / بازگشت=back" {
		t.Fatal(got)
	}
	p.put(200, "~layout.help", lay(nil, r("menu.buy", "nav.back"), r("@data")))
	if got := build(); got != "خرید=buy بازگشت=back / آلمان=l1 / هلند=l2" {
		t.Fatal(got)
	}
	if got := b.Markup(context.Background(), NewKeyboard("help")); got != nil {
		t.Fatal(got)
	}
}

func TestAColourIsTheOwnersOrNone(t *testing.T) {
	p, b := menuPanel(t, Options{})
	p.put(200, "~style.menu.buy", "success")
	if got := b.Inline(context.Background(), "home", product).InlineKeyboard[0][0].Style; got != "success" {
		t.Fatal(got)
	}
	p.put(400, "~style.menu.buy", "rainbow")
}

func TestTheViewCarriesTheArrangement(t *testing.T) {
	p, _ := menuPanel(t, Options{Shown: func(_ context.Context, key string) bool { return key != "menu.wallet" }})
	p.put(200, "~own.site1", linkDef, "~label.site1", "سایت", "~layout.home", lay(r("menu.services"), r("menu.wallet"), r("~site1", "menu.buy")))
	var v struct {
		Screens []struct {
			ID     string
			Custom bool
			Layout Layout
		}
		Buttons []struct {
			Key string
			Off bool
		}
		Own []struct{ ID, Kind string }
	}
	if err := json.Unmarshal(p.call("GET", "/api/texts", "", 200), &v); err != nil {
		t.Fatal(err)
	}
	home := v.Screens[0]
	if !home.Custom || !slices.EqualFunc(home.Layout.Rows, [][]string{{"menu.wallet"}, {"~site1", "menu.buy"}}, slices.Equal[[]string]) || !slices.Equal(home.Layout.Off, r("menu.services")) {
		t.Fatalf("%+v", home)
	}
	if len(v.Own) != 1 || !v.Buttons[2].Off {
		t.Fatalf("%+v %+v", v.Own, v.Buttons)
	}
	p.call("GET", "/api/texts/~layout.home/history", "", 200)
}

func TestARepeatedKeyMovesAsItsListWhereTheLayoutPutsIt(t *testing.T) {
	p, b := menuPanel(t, Options{})
	p.put(200, "~layout.home", lay(nil, r("menu.services"), r("menu.buy"), r("menu.wallet")))
	slot := func(key, label string) Slot {
		return Slot{Key: key, Button: tg.InlineKeyboardButton{Text: label, CallbackData: label}}
	}
	k := NewKeyboard("home").Row(slot("menu.buy", "a")).Row(slot("menu.buy", "b")).Row(slot("menu.wallet", "w"))
	if got := drawn(b.Markup(context.Background(), k)); got != "a=a / b=b / w=w" {
		t.Fatal(got)
	}
}

// A message that cannot carry buttons takes no layout.
func TestANoticeTakesNoButtons(t *testing.T) {
	book, err := New(Registry{Start: "s", Texts: []Text{{Key: "t", Group: "g", Title: "t", When: "w", Default: "x"}},
		Screens: []Screen{{ID: "s", Text: "t", NoKeys: true}}}, NewMemStore(time.Now), Options{})
	if err != nil {
		t.Fatal(err)
	}
	value := `{"rows":[],"off":[]}`
	if _, err := book.home.normaliseLayout("s", Override{Value: &value}); err == nil {
		t.Fatal("a layout was taken")
	}
	if kb := book.Extra(context.Background(), "t"); kb != nil {
		t.Fatalf("%+v", kb)
	}
}

// A keyboard built without keys is matched by the labels its screen declares.
func TestABuiltKeyboardIsArrangedByItsLabels(t *testing.T) {
	p, b := menuPanel(t, Options{})
	p.put(200, "~layout.help", lay(nil, r("menu.buy", "nav.back"), r("@data")))
	built := &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{
		{{Text: "آلمان", CallbackData: "l1"}},
		{{Text: "خرید (3)", CallbackData: "buy"}},
		{{Text: "", CallbackData: "hidden"}},
		{{Text: "بازگشت", CallbackData: "back"}},
	}}
	got := drawn(b.Arranged(context.Background(), "help", built))
	if got != "خرید (3)=buy بازگشت=back / آلمان=l1" {
		t.Fatal(got)
	}
}
