package botui

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/mrjvadi/ads/internal/notify"
	"github.com/mrjvadi/ads/internal/service"
	"github.com/mrjvadi/ads/internal/store"
	contracts "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

var persianDigit = regexp.MustCompile(`[۰-۹٠-٩]`)

// checkScreen is the guide's mechanical rules for one rendered screen: no
// Latin word and no Persian digit outside the owner's own words; the first
// line starts with an icon; at most two buttons per row; at most one coloured
// button.
func checkScreen(t *testing.T, name, text, kb string) {
	t.Helper()
	plain := stripLatinAllowed(text)
	if m := latinWord.FindString(plain); m != "" {
		t.Errorf("%s: Latin word %q in:\n%s", name, m, text)
	}
	if m := persianDigit.FindString(text); m != "" {
		t.Errorf("%s: Persian digit in:\n%s", name, text)
	}
	first := strings.TrimSpace(tagSpan.ReplaceAllString(text, ""))
	if r := []rune(first); len(r) == 0 || r[0] < 0x2000 || unicode.IsLetter(r[0]) {
		t.Errorf("%s: the first line has no icon:\n%s", name, text)
	}
	if kb == "" {
		return
	}
	var m tg.InlineKeyboardMarkup
	if err := json.Unmarshal([]byte(kb), &m); err != nil {
		t.Fatalf("%s: keyboard: %v", name, err)
	}
	coloured := 0
	for _, row := range m.InlineKeyboard {
		if len(row) > 2 {
			t.Errorf("%s: %d buttons in a row", name, len(row))
		}
		for _, b := range row {
			if b.Style != "" {
				coloured++
			}
			if w := latinWord.FindString(stripLatinAllowed(b.Text)); w != "" {
				t.Errorf("%s: Latin word %q in button %q", name, w, b.Text)
			}
			if persianDigit.MatchString(b.Text) {
				t.Errorf("%s: Persian digit in button %q", name, b.Text)
			}
		}
	}
	if coloured > 1 {
		t.Errorf("%s: %d coloured buttons", name, coloured)
	}
}

var (
	reB    = regexp.MustCompile(`</?b>`)
	reI    = regexp.MustCompile(`</?i>`)
	reCode = regexp.MustCompile(`</?code>`)
)

func render(text string) string {
	text = reB.ReplaceAllString(text, "**")
	text = reI.ReplaceAllString(text, "_")
	text = reCode.ReplaceAllString(text, "`")
	return html.UnescapeString(text)
}

func renderKb(kb string) string {
	if kb == "" {
		return "(no buttons)\n"
	}
	var m tg.InlineKeyboardMarkup
	if err := json.Unmarshal([]byte(kb), &m); err != nil {
		return "(bad keyboard)\n"
	}
	var b strings.Builder
	for i, row := range m.InlineKeyboard {
		var parts []string
		for _, x := range row {
			p := x.Text
			if x.Style != "" {
				p = "[" + x.Style + "] " + p
			}
			switch {
			case x.URL != "":
				p += "  -> " + x.URL
			case x.CopyText != nil:
				p += "  (copy)"
			default:
				p += "  (" + x.CallbackData + ")"
			}
			parts = append(parts, p)
		}
		fmt.Fprintf(&b, "row %d: %s\n", i+1, strings.Join(parts, "  |  "))
	}
	return b.String()
}

// screen is one screen as a person gets it, in both of its forms.
type screen struct {
	name, html, rich, kb string
}

// walker drives the bot and keeps what it showed.
type walker struct {
	t       *testing.T
	h       *harness
	screens []screen
}

func (w *walker) add(name, html, rich, kb string) {
	w.screens = append(w.screens, screen{name, html, rich, kb})
}

// quiet runs an action that sends exactly one message, unrecorded.
func (w *walker) quiet(user int64, act func()) sent {
	w.t.Helper()
	before := len(w.h.tg.texts(user))
	act()
	return w.h.wait(user, before+1)
}

func (w *walker) step(user int64, name string, act func()) sent {
	w.t.Helper()
	s := w.quiet(user, act)
	w.add(name, s.Text, s.Rich, s.Kb)
	return s
}

func (w *walker) press(user int64, name, data string) sent {
	w.t.Helper()
	return w.step(user, name, func() { w.h.press(user, data) })
}

func (w *walker) say(user int64, name, text string) sent {
	w.t.Helper()
	return w.step(user, name, func() { w.h.say(user, text) })
}

func (w *walker) notice(name string, p *page.Page, m *tg.InlineKeyboardMarkup) {
	kb := ""
	if m != nil {
		raw, _ := json.Marshal(m)
		kb = string(raw)
	}
	w.add(name, p.HTML(), p.Rich(), kb)
}

const eve = int64(3003)

func (w *walker) firstSteps() {
	h := w.h
	w.say(eve, "منو، کاربر تازه", "/start")
	w.press(eve, "راهنما", "help")
	w.press(eve, "کمپین‌های من، خالی", "list:0")
	w.press(eve, "موجودی", "bal")
	h.ads.credit = 3_000_000_000
	w.press(eve, "موجودی با اعتبار داخلی", "bal")
	h.ads.credit = 0
}

func (w *walker) joinWizard() {
	h, t := w.h, w.t
	w.press(alice, "انتخاب نوع کمپین", "nw")
	w.press(alice, "مرحلهٔ 1: کانال", "nj")
	s := w.step(alice, "مرحلهٔ 2: کانال پیدا شد", func() {
		h.send(alice, &tg.Message{Text: "پست", ForwardFromChat: &tg.Chat{ID: -1002217451908, Type: "channel", Title: "اخبار فناوری"}})
	})
	w.press(alice, "مرحلهٔ 3: قیمت", button(t, s, "همین باشد"))
	w.say(alice, "قیمت با ویرگول", "1,5")
	w.say(alice, "قیمت ناخوانا", "ارزان")
	conf := w.say(alice, "خلاصهٔ کمپین پیش از ثبت", "۱٫۵")
	w.press(alice, "کمپین ثبت شد", button(t, conf, "ثبت برای بررسی"))
	w.quiet(alice, func() { h.press(alice, "nj") })
	w.press(alice, "لغو با دکمه", "x")
	w.say(alice, "لغو با دستور", "/cancel")
	w.quiet(alice, func() { h.press(alice, "nj") })
	w.step(alice, "پست از گروه", func() { h.send(alice, &tg.Message{Text: "پست", ForwardFromChat: &tg.Chat{ID: 5, Type: "group"}}) })
	w.say(alice, "کانال پیدا نشد", "@nosuchchan")
	w.say(alice, "عدد مثبت به‌جای عدد کانال", "12345")
	w.say(alice, "آدرس نادرست", "https://t.me/+abc")
	w.say(alice, "مرحلهٔ 2: عنوان دلخواه", "-1002217451908")
	w.quiet(alice, func() { h.say(alice, "/cancel") })
}

func (w *walker) viewWizard() {
	h, t := w.h, w.t
	w.press(alice, "بنر، مرحلهٔ 1: عنوان", "nvw")
	w.say(alice, "بنر، مرحلهٔ 2: تبلیغ", "تخفیف پاییزی")
	w.step(alice, "بنر، تبلیغ خالی", func() { h.send(alice, &tg.Message{Text: " "}) })
	w.step(alice, "بنر، مرحلهٔ 3: دکمه", func() { h.send(alice, &tg.Message{Text: "تا آخر هفته 30 درصد تخفیف"}) })
	w.say(alice, "بنر، دکمهٔ نادرست", "خرید")
	price := w.press(alice, "بنر، مرحلهٔ 4: قیمت", "nb0")
	_ = price
	conf := w.say(alice, "بنر، خلاصه پیش از ثبت", "۲")
	w.press(alice, "بنر ثبت شد", button(t, conf, "ثبت"))
}

func (w *walker) campaigns() {
	h := w.h
	mk := func(c contracts.Campaign) {
		c.CreatedAt = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
		seed(h, "user:1001", c)
	}
	ton := money
	mk(contracts.Campaign{ID: 11, Title: "کانال اخبار فناوری", State: contracts.StateActive, Readiness: contracts.ReadinessCovered, Budget: ton(5_000_000_000), Spent: ton(1_200_000_000), Joined: 240, Members: 198})
	mk(contracts.Campaign{ID: 12, Title: "فروشگاه کتاب نیلوفر", State: contracts.StatePending})
	mk(contracts.Campaign{ID: 13, Title: "آموزش آشپزی مریم", State: contracts.StatePaused, Budget: ton(2_000_000_000), Spent: ton(500_000_000), Joined: 61, Members: 52})
	mk(contracts.Campaign{ID: 14, Title: "تخفیف روز", State: contracts.StateExhausted, Budget: ton(1_000_000_000), Spent: ton(1_000_000_000), Joined: 140, Members: 101})
	mk(contracts.Campaign{ID: 15, Title: "شرط‌بندی ورزشی", State: contracts.StateRejected, Refunded: ton(1_000_000_000), Budget: ton(1_000_000_000), Note: "محتوای کانال با قوانین سازگار نیست"})
	mk(contracts.Campaign{ID: 16, Title: "کانال ورزشی آزادی", State: contracts.StateActive, Budget: ton(3_000_000_000), Spent: ton(1_500_000_000), Joined: 120, Members: 100})
	mk(contracts.Campaign{ID: 17, Title: "بنر جشنوارهٔ یلدا", Kind: contracts.KindView, State: contracts.StateActive, Budget: ton(4_000_000_000), Spent: ton(820_000_000), Views: 4100})
	mk(contracts.Campaign{ID: 18, Title: "پادکست شب‌ها", State: contracts.StateActive, Readiness: contracts.ReadinessNeeds, Budget: ton(2_000_000_000)})
	gap := &contracts.CoverageGap{ValidUntil: time.Date(2026, 12, 20, 14, 30, 0, 0, time.UTC)}
	mk(contracts.Campaign{ID: 19, Title: "گلخانهٔ سبز", State: contracts.StateActive, LinkState: contracts.LinkStateFailed, Gap: gap, Budget: ton(1_000_000_000)})
	h.ads.readiness = map[int64]contracts.Readiness{18: {ID: 18, State: contracts.ReadinessNeeds, Bots: shownBots()}}

	w.say(alice, "منو با وضعیت", "/start")
	h.ads.listErr = errorsv1.New(errorsv1.CodeUnavailable, "down")
	w.say(alice, "منو وقتی سرویس جواب نمی‌دهد", "/start")
	w.press(alice, "فهرست وقتی سرویس جواب نمی‌دهد", "list:0")
	h.ads.listErr = nil
	w.press(alice, "فهرست کمپین‌ها، صفحهٔ 1", "list:0")
	w.press(alice, "فهرست کمپین‌ها، صفحهٔ 2", "list:1")
	for _, c := range []struct {
		id   int
		name string
	}{{11, "کمپین در حال اجرا"}, {12, "کمپین در انتظار بررسی"}, {13, "کمپین متوقف"}, {14, "کمپین با بودجهٔ تمام‌شده"}, {15, "کمپین ردشده"}, {17, "کمپین بازدید"}, {19, "کمپین با قطع ربات و لینک"}} {
		w.press(alice, c.name, fmt.Sprintf("c:%d", c.id))
	}
	w.press(alice, "کمپین منتظر ربات ممبر", "c:18")
	h.ads.readiness[18] = contracts.Readiness{ID: 18, State: contracts.ReadinessNeeds}
	w.press(alice, "فهرست ربات‌ها در دسترس نیست", "c:18")
	w.press(alice, "کمپین پیدا نشد", "c:999")
}

// shownBots are member bots as the screens name them.
func shownBots() []contracts.MemberBot {
	var out []contracts.MemberBot
	for _, name := range []string{"member_alef_bot", "member_be_bot"} {
		out = append(out, contracts.MemberBot{Username: name, AddURL: "https://t.me/" + name + "?startchannel&admin=invite_users"})
	}
	return out
}

func (w *walker) reports() {
	h := w.h
	n := func(i int) *int { return &i }
	start := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	h.ads.reports = map[int64]contracts.Report{11: {ID: "J7K2QXAB", Label: "کانال اخبار فناوری", State: "running", Run: 2,
		Times: &contracts.ReportTimes{StartedAt: start}, Viewers: n(1830), Joined: n(240), StillIn: n(198), Left: n(42),
		Remaining: &contracts.ReportRemaining{Members: n(260)}}}
	w.press(alice, "گزارش کمپین", "rp:11")
	w.say(alice, "گزارش اشتراکی در دسترس نیست", "/start r_NOPE2345")
}

func (w *walker) funding() {
	h, t := w.h, w.t
	w.press(alice, "شارژ: مبلغ", "fd:11")
	w.say(alice, "شارژ: مبلغ نادرست", "abc")
	w.say(alice, "شارژ: موجودی کم است", "50")
	s := w.say(alice, "شارژ: تأیید", "2")
	w.press(alice, "شارژ انجام شد", button(t, s, "✅ شارژ"))
	w.press(alice, "شارژ ممکن نیست", "fd:15")
	h.ads.fundErr = errorsv1.New(errorsv1.CodeFailedPrecondition, "x").WithReason("insufficient_funds")
	w.quiet(alice, func() { h.press(alice, "fd:11") })
	s = w.quiet(alice, func() { h.say(alice, "1") })
	w.press(alice, "شارژ: کیف پول کافی نبود", button(t, s, "✅ شارژ"))
	h.ads.fundErr = timeoutErr()
	w.quiet(alice, func() { h.press(alice, "fd:16") })
	s = w.quiet(alice, func() { h.say(alice, "1") })
	w.press(alice, "شارژ: پاسخی نرسید", button(t, s, "✅ شارژ"))
	h.ads.fundErr = nil
}

func (w *walker) changes() {
	h, t := w.h, w.t
	s := w.press(alice, "توقف: تأیید", "ps:11")
	w.press(alice, "کمپین متوقف شد", button(t, s, "توقف کمپین"))
	s = w.press(alice, "ادامه: تأیید", "ps:11")
	w.press(alice, "کمپین ادامه پیدا کرد", button(t, s, "ادامهٔ کمپین"))
	s = w.quiet(alice, func() { h.press(alice, "ps:11") })
	h.ads.get("user:1001", 11).State = contracts.StatePaused
	w.press(alice, "وضعیت عوض شده بود", button(t, s, "توقف کمپین"))
	w.press(alice, "توقف ممکن نیست", "ps:15")
	s = w.press(alice, "حذف: تأیید با برگشت پول", "dl:13")
	w.press(alice, "کمپین حذف شد", button(t, s, "حذف کمپین"))
	s = w.press(alice, "حذف: چیزی برای برگشت نیست", "dl:12")
	w.press(alice, "حذف شد، بدون برگشت", button(t, s, "حذف کمپین"))
	w.press(alice, "حذف ممکن نیست", "dl:15")
	w.press(alice, "دکمهٔ منقضی", "nok:neverissued")
	w.press(alice, "دکمهٔ قدیمی", "oldthing:1")
	h.ads.deleteErr = errorsv1.New(errorsv1.CodeInternal, "boom")
	s = w.quiet(alice, func() { h.press(alice, "dl:16") })
	w.press(alice, "خطای داخلی", button(t, s, "حذف کمپین"))
	h.ads.deleteErr = nil
}

func (w *walker) notices() {
	const bot = "my_ads_bot"
	decided := func(name string, c contracts.Campaign) {
		p, m := notify.Message(c, bot)
		w.notice(name, p, m)
	}
	decided("اعلان: تأیید و اجرا", contracts.Campaign{ID: 21, Title: "اخبار فناوری", State: contracts.StateActive, Readiness: contracts.ReadinessCovered})
	decided("اعلان: تأیید، منتظر ربات ممبر", contracts.Campaign{ID: 21, Title: "اخبار فناوری", State: contracts.StateActive, Readiness: contracts.ReadinessNeeds})
	decided("اعلان: تأیید بنر", contracts.Campaign{ID: 21, Title: "جشنوارهٔ یلدا", Kind: contracts.KindView, State: contracts.StateActive})
	decided("اعلان: تأیید، بدون بودجه", contracts.Campaign{ID: 22, Title: "فروشگاه کتاب نیلوفر", State: contracts.StateExhausted})
	decided("اعلان: رد شد", contracts.Campaign{ID: 23, Title: "شرط‌بندی ورزشی", State: contracts.StateRejected, Note: "محتوای کانال با قوانین سازگار نیست", Refunded: money(1_000_000_000)})
	ready := func(name string, c contracts.Campaign, r contracts.Readiness) {
		p, m := notify.ReadinessMessage(c, r)
		w.notice(name, p, m)
	}
	needs := contracts.Readiness{State: contracts.ReadinessNeeds, Bots: shownBots()}
	covered := contracts.Readiness{State: contracts.ReadinessCovered}
	camp := contracts.Campaign{ID: 18, Title: "پادکست شب‌ها"}
	ready("اعلان: ربات ممبر لازم است", camp, needs)
	ready("اعلان: کمپین فعال شد", camp, covered)
	ready("اعلان: منتظر لینک", contracts.Campaign{ID: 18, Title: "پادکست شب‌ها", LinkState: contracts.LinkStatePending}, covered)
	until := time.Date(2026, 12, 20, 14, 30, 0, 0, time.UTC)
	ready("اعلان: ربات ممبر خارج شد", contracts.Campaign{ID: 19, Title: "گلخانهٔ سبز", Gap: &contracts.CoverageGap{ValidUntil: until, Members: 84}}, needs)
	for _, e := range []struct{ name, reason string }{{"اعلان: پایان با سقف عضو", contracts.EndMembers}, {"اعلان: پایان با زمان", contracts.EndTime}} {
		p, m := notify.EndedMessage("اخبار فناوری", e.reason)
		w.notice(e.name, p, m)
	}
	w.notice("اعلان مدیر: خروج ربات", notify.GapMessage(service.Gap{Gap: store.Gap{ChatID: -1002217451908, ValidUntil: until, Members: 84, RemovedBy: 7001, RemovedByName: "علی رضایی"}, Campaigns: []string{"گلخانهٔ سبز"}}), nil)
	w.notice("اعلان مدیر: سقف لینک", notify.LinkLimitMessage(-1002217451908, 120), nil)
}

func walk(t *testing.T, rich bool) []screen {
	t.Helper()
	t0 = t
	h := start(t)
	h.rich.Store(rich)
	h.pics.files["x"] = tinyPNG(t)
	w := &walker{t: t, h: h}
	w.firstSteps()
	w.joinWizard()
	w.viewWizard()
	w.campaigns()
	w.reports()
	w.funding()
	w.changes()
	w.notices()
	return w.screens
}

// TestScreensDoc walks every screen through the fake Bot API, checks the
// guide's rules on each, and writes docs/bot-screens.md for review; with
// BOTSHOTS_DIR set it also writes ads.json for the screenshot tool.
func TestScreensDoc(t *testing.T) {
	screens := walk(t, false)
	var doc strings.Builder
	doc.WriteString("# adsbot screens\n\nGenerated by `TestScreensDoc` (go test ./internal/botui). Every screen as the fake Bot API received it:\nthe text (`**bold**`, `_italic_`, `` `code` ``), then the buttons row by row; the colour is `[primary]`, `[success]` or `[danger]`.\nThe text in parentheses is the callback data; `->` is a link button.\n")
	seen := map[string]bool{}
	for _, s := range screens {
		if seen[s.name] {
			t.Errorf("two screens are named %q", s.name)
		}
		seen[s.name] = true
		checkScreen(t, s.name, s.html, s.kb)
		fmt.Fprintf(&doc, "\n## %s\n\n```\n%s\n```\n\n```\n%s```\n", s.name, strings.TrimSpace(render(s.html)), renderKb(s.kb))
	}
	if err := os.MkdirAll("../../docs", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("../../docs", "bot-screens.md"), []byte(doc.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("BOTSHOTS_DIR"); dir != "" {
		writeShots(t, dir, screens)
	}
}

// The rich form reaches Telegram as such, with the same screens in the same
// order, and never as an unfilled message key.
func TestEveryScreenHasARichForm(t *testing.T) {
	rich := 0
	for _, s := range walk(t, true) {
		if strings.Contains(s.rich, "<h3>") {
			rich++
		}
		if s.html == "…" || s.rich == "…" {
			t.Errorf("%s: an unknown message", s.name)
		}
	}
	if rich < 70 {
		t.Fatalf("only %d screens went out rich", rich)
	}
}

type shotButton struct {
	Text  string `json:"text"`
	Style string `json:"style"`
	Kind  string `json:"kind"`
}

type shot struct {
	Name string         `json:"name"`
	HTML string         `json:"html"`
	Rich string         `json:"rich"`
	Rows [][]shotButton `json:"rows"`
}

func shotRows(t *testing.T, kb string) [][]shotButton {
	t.Helper()
	rows := [][]shotButton{}
	if kb == "" {
		return rows
	}
	var m tg.InlineKeyboardMarkup
	if err := json.Unmarshal([]byte(kb), &m); err != nil {
		t.Fatal(err)
	}
	for _, row := range m.InlineKeyboard {
		var out []shotButton
		for _, b := range row {
			kind := "callback"
			switch {
			case b.URL != "":
				kind = "url"
			case b.CopyText != nil:
				kind = "copy"
			}
			out = append(out, shotButton{b.Text, b.Style, kind})
		}
		rows = append(rows, out)
	}
	return rows
}

func writeShots(t *testing.T, dir string, screens []screen) {
	t.Helper()
	rich := walk(t, true)
	if len(rich) != len(screens) {
		t.Fatalf("%d rich screens for %d plain ones", len(rich), len(screens))
	}
	out := struct {
		Bot     string `json:"bot"`
		Screens []shot `json:"screens"`
	}{Bot: "تبلیغات"}
	for i, s := range screens {
		form := rich[i].rich
		if form == "" {
			form = s.html // the framework's own message, always plain
		}
		out.Screens = append(out.Screens, shot{s.name, s.html, form, shotRows(t, s.kb)})
	}
	raw, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ads.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
