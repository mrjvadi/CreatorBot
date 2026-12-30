package botui

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/notify"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// This file drives every screen of creatorbot through the fake Bot API, checks
// each against the UX guide (rules/22-bot-ux.md), and writes
// docs/bot-screens.md so the UI can be reviewed without a Telegram client.

type shotBtn struct {
	Text, Data, URL, Style, Copy string
}

type shot struct {
	Name   string
	Method string
	Text   string
	Rich   string
	Rows   [][]shotBtn
}

func shotsFrom(cs []call) []shot {
	var out []shot
	for _, c := range cs {
		if c.Method != "sendMessage" && c.Method != "editMessageText" && c.Method != "sendRichMessage" {
			continue
		}
		txt, _ := c.P["text"].(string)
		sh := shot{Method: c.Method, Text: txt}
		if rich, ok := c.P["rich_message"].(map[string]any); ok {
			sh.Rich, _ = rich["html"].(string)
		}
		rm, _ := c.P["reply_markup"].(map[string]any)
		rows, _ := rm["inline_keyboard"].([]any)
		for _, r := range rows {
			var row []shotBtn
			for _, b := range r.([]any) {
				m := b.(map[string]any)
				s := func(k string) string { v, _ := m[k].(string); return v }
				cp := ""
				if ct, ok := m["copy_text"].(map[string]any); ok {
					cp, _ = ct["text"].(string)
				}
				row = append(row, shotBtn{s("text"), s("callback_data"), s("url"), s("style"), cp})
			}
			sh.Rows = append(sh.Rows, row)
		}
		out = append(out, sh)
	}
	return out
}

var (
	reCode   = regexp.MustCompile(`(?s)<code>.*?</code>`)
	reTag    = regexp.MustCompile(`<[^>]+>`)
	reHandle = regexp.MustCompile(`@\w+`)
	reURL    = regexp.MustCompile(`https?://\S+`)
	reLatin  = regexp.MustCompile(`[A-Za-z۰-۹٠-٩]`) // no bot writes Persian digits
)

// latinOutsideCode is what is left of a message once the allowed Latin is
// removed: <code> values, @usernames, links and the words TON and VPN.
func latinOutsideCode(text string) string {
	s := reCode.ReplaceAllString(text, "")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = reURL.ReplaceAllString(s, "")
	s = reHandle.ReplaceAllString(s, "")
	s = strings.NewReplacer("TON", "", "VPN", "").Replace(s)
	return reLatin.FindString(s)
}

var reTitle = regexp.MustCompile(`^<b>([^\sA-Za-z0-9<][^<]*)</b>`)

func isNav(b shotBtn) bool {
	return strings.Contains(b.Text, "بازگشت") || strings.Contains(b.Text, "منوی اصلی") || b.Text == "انصراف"
}

// checkScreen holds one rendered message to the guide.
func checkScreen(t *testing.T, s shot) {
	t.Helper()
	// An error is «⚠️ what happened. what to do.» (guide §6), not a titled page.
	if !reTitle.MatchString(s.Text) && !strings.HasPrefix(s.Text, "⚠️ ") {
		t.Errorf("[%s] title is missing its icon or bold: %q", s.Name, firstLine(s.Text))
	}
	if l := latinOutsideCode(s.Text); l != "" {
		t.Errorf("[%s] Latin %q outside <code>/@name/link in:\n%s", s.Name, l, s.Text)
	}
	styled := 0
	for ri, row := range s.Rows {
		if len(row) > 2 {
			t.Errorf("[%s] row %d has %d buttons", s.Name, ri, len(row))
		}
		for _, b := range row {
			if b.Style != "" {
				styled++
			}
			if b.Text == "" {
				t.Errorf("[%s] empty button label", s.Name)
			}
			if len(b.Data) > 64 {
				t.Errorf("[%s] callback_data %q is over 64 bytes", s.Name, b.Data)
			}
			if l := latinOutsideCode(b.Text); l != "" {
				t.Errorf("[%s] Latin %q in button %q", s.Name, l, b.Text)
			}
		}
	}
	if styled > 1 {
		t.Errorf("[%s] %d coloured buttons", s.Name, styled)
	}
	// Navigation last. The menu's own last row is the cross-bot links; a
	// receipt (no keyboard) has none.
	if n := len(s.Rows); n > 0 && !strings.HasPrefix(s.Text, "<b>🏠") {
		last := s.Rows[n-1]
		ok := false
		for _, b := range last {
			ok = ok || isNav(b)
		}
		// Pagination and the status screen's own row are allowed before nav only;
		// every screen must end on nav, back or cancel.
		if !ok {
			t.Errorf("[%s] last row is not navigation: %+v", s.Name, last)
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// plain renders Telegram HTML for the review file.
func plain(s string) string {
	r := strings.NewReplacer("<b>", "**", "</b>", "**", "<i>", "_", "</i>", "_", "<code>", "`", "</code>", "`")
	return html.UnescapeString(r.Replace(s))
}

func writeShots(t *testing.T, shots []shot) {
	var b strings.Builder
	b.WriteString("# صفحه‌های creatorbot (تولیدشده از تست؛ دستی ویرایش نکنید)\n\n")
	b.WriteString("هر بخش یک پیام است همان‌طور که از Bot API جعلی بیرون آمده: متن، بعد دکمه‌ها ردیف‌به‌ردیف. ")
	b.WriteString("`[primary]`/`[success]`/`[danger]` رنگ دکمه است؛ `→ url` لینک؛ `⧉ copy` دکمهٔ کپی. ")
	b.WriteString("بازتولید: `go test ./internal/botui -run TestScreensFollowTheGuideAndWriteTheReviewFile`.\n")
	for _, s := range shots {
		kind := "پیام جدید"
		if s.Method == "editMessageText" {
			kind = "ویرایش همان پیام"
		}
		fmt.Fprintf(&b, "\n---\n\n## %s  _(%s)_\n\n", s.Name, kind)
		for _, l := range strings.Split(plain(s.Text), "\n") {
			b.WriteString("> " + l + "\n")
		}
		if len(s.Rows) == 0 {
			b.WriteString("\n_(بدون دکمه)_\n")
			continue
		}
		b.WriteString("\n```\n")
		for _, row := range s.Rows {
			var cells []string
			for _, bt := range row {
				c := "[ " + bt.Text + " ]"
				if bt.Style != "" {
					c += " [" + bt.Style + "]"
				}
				switch {
				case bt.URL != "":
					c += " → " + bt.URL
				case bt.Copy != "":
					c += " ⧉ " + bt.Copy
				}
				cells = append(cells, c)
			}
			b.WriteString(strings.Join(cells, "   |   ") + "\n")
		}
		b.WriteString("```\n")
	}
	path := filepath.Join("..", "..", "docs", "bot-screens.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

type recSender struct{}

func (recSender) Send(context.Context, int64, botkit.Screen, *tg.InlineKeyboardMarkup) error {
	return nil
}

// walk drives every screen of the bot once, with Telegram's rich form on or
// off, and returns what went out.
func walk(t *testing.T, rich bool) []shot {
	t.Helper()
	h := newHarness(t)
	if rich {
		h.bot.Sender().Rich = func() bool { return true }
	}
	h.chk.title = "فروشگاه من"
	h.be.cat.Products[0].Description = "فروش فایل با کد دریافت"
	var all []shot
	mark := 0
	step := func(name string, f func()) {
		t.Helper()
		f()
		cs := h.tg.all()
		for _, s := range shotsFrom(cs[mark:]) {
			s.Name = name
			all = append(all, s)
		}
		mark = len(cs)
	}
	// A second catalog product with a long-term plan, to show cards.
	h.be.cat.Products[0].Plans = append(h.be.cat.Products[0].Plans,
		creatorv1.Plan{ID: "plan-year", Title: "سالانه", Price: creatorv1.Money{Asset: "TON", Minor: 18_000_000_000}, TermDays: 365, Renewable: true, GraceDays: 7})

	step("منوی اصلی (کاربر تازه)", func() { h.say(alice, "/start") })
	step("راهنما", func() { h.say(alice, "/help") })
	step("فروشگاه", func() { h.press(alice, "sh:") })
	step("محصول و پلن‌ها", func() { h.press(alice, "pr:prod1") })
	step("پلن (لینک عمیق)", func() { h.say(alice, "/start buy_plan-basic") })
	step("خرید: درخواست توکن", func() { h.press(alice, "bu:plan-basic") })
	step("خرید: متن اشتباه", func() { h.say(alice, "سلام") })
	step("خرید: توکن رد شد", func() { h.say(alice, "123456789:AAWrongTokenButTheRightShape_0123456789") })
	step("خرید: تأیید", func() { h.say(alice, rentedTok) })
	confirm := h.mustBtn("و ساخت ربات").Data
	step("خرید: وضعیت در حال ساخت", func() { h.press(alice, confirm) })
	st := h.mustBtn("تازه‌سازی").Data
	h.be.setState("pur_000000000000000000000001", "completed", anInstance)
	addInst(h, anInstance, alice)
	step("خرید: وضعیت آماده", func() { h.press(alice, st) })
	h.be.setState("pur_000000000000000000000001", "failed", "")
	step("خرید: وضعیت ناموفق با استرداد", func() { h.press(alice, st) })

	h.be.bal[UserRef(alice)] = ton(500_000_000)
	step("خرید: موجودی کافی نیست", func() { h.press(alice, "bu:plan-basic"); h.say(alice, rentedTok) })
	h.be.bal[UserRef(alice)] = ton(5_000_000_000)

	h.be.newState, h.be.failure = "refused", "your balance does not cover this purchase"
	step("خرید: رد شد (موجودی)", func() {
		h.press(alice, "bu:plan-basic")
		h.say(alice, rentedTok)
		h.press(alice, h.mustBtn("و ساخت ربات").Data)
	})
	h.be.newState, h.be.failure = "refused", "policy"
	step("خرید: رد شد (دیگر)", func() {
		h.press(alice, "bu:plan-basic")
		h.say(alice, rentedTok)
		h.press(alice, h.mustBtn("و ساخت ربات").Data)
	})
	h.be.newState, h.be.failure = "provisioning", ""
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeFailedPrecondition, "dup").WithReason(creatorv1.ReasonBotAlreadyActive)}
	step("خرید: ربات تکراری", func() {
		h.press(alice, "bu:plan-basic")
		h.say(alice, rentedTok)
		h.press(alice, h.mustBtn("و ساخت ربات").Data)
	})
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeDeadlineExceeded, "no reply")}
	step("خرید: پاسخ نرسید (دکمهٔ همان کلید می‌ماند)", func() {
		h.press(alice, "bu:plan-basic")
		h.say(alice, rentedTok)
		h.press(alice, h.mustBtn("و ساخت ربات").Data)
	})
	step("خرید: پلن رایگان", func() { h.press(alice, "bu:plan-free"); h.say(alice, rentedTok) })

	step("ربات‌های من", func() { h.press(alice, "ib:") })
	realBots(h, bobby)
	step("ربات‌های من (چند ربات)", func() { h.press(bobby, "ib:") })
	step("جزئیات ربات (عنوان انگلیسی محصول)", func() { h.press(bobby, "in:"+realBot(1)) })
	step("جزئیات ربات", func() { h.press(alice, "in:"+anInstance) })
	step("تمدید: تأیید", func() { h.press(alice, "rn:"+anInstance) })
	step("تمدید: انجام شد", func() { h.press(alice, h.mustBtn("و تمدید").Data) })
	step("خاموش کردن تمدید خودکار: تأیید", func() { h.press(alice, "ca:"+anInstance) })
	step("خاموش کردن تمدید خودکار: انجام شد", func() { h.press(alice, h.mustBtn("خاموش کردن").Data) })
	step("روشن کردن تمدید خودکار: تأیید", func() { h.press(alice, "rs:"+anInstance) })
	i := h.be.insts[anInstance]
	i.ExpiresAt, i.GraceUntil, i.Cancelled = testNow.Add(3*24*time.Hour), testNow.Add(6*24*time.Hour), false
	h.be.insts[anInstance] = i
	step("منوی اصلی (ربات رو به پایان)", func() { h.say(alice, "/start") })
	i.ExpiresAt, i.GraceUntil = testNow.Add(-time.Hour), testNow.Add(2*24*time.Hour)
	h.be.insts[anInstance] = i
	step("جزئیات ربات (در مهلت)", func() { h.press(alice, "in:"+anInstance) })
	h.be.bal[UserRef(alice)] = ton(100_000_000)
	step("تمدید: موجودی کافی نیست", func() { h.press(alice, "rn:"+anInstance) })
	h.be.bal[UserRef(alice)] = ton(5_000_000_000)

	step("خریدها", func() { h.press(alice, "pu:0") })
	for k := 0; k < 6; k++ {
		h.be.Purchase(context.Background(), creatorv1.PurchaseRequest{User: UserRef(alice), Plan: "plan-basic", Key: fmt.Sprintf("k%d", k), Title: "t", Username: "u_bot"})
	}
	step("خریدها (صفحهٔ اول)", func() { h.press(alice, "pu:0") })
	step("موجودی", func() { h.press(alice, "wl:") })
	step("دکمهٔ قدیمی", func() { h.press(alice, "zz:old") })
	step("لغو کار فعلی", func() { h.press(alice, "bu:plan-basic"); h.say(alice, "/cancel") })
	step("توکن بیرون از جریان", func() { h.say(alice, rentedTok) })
	step("پلن ناموجود", func() {
		h.be.purchaseErr = nil
		h.be.mu.Lock()
		h.be.cat.Products = nil
		h.be.mu.Unlock()
		h.press(alice, "bu:nope")
	})

	// empty states, on a user with nothing
	step("ربات‌های من (خالی)", func() { h.press(mallory, "ib:") })
	step("خریدها (خالی)", func() { h.press(mallory, "pu:0") })
	step("فروشگاه (خالی)", func() { h.press(mallory, "sh:") })
	return all
}

// noticeShots are creatord's notices, composed as it sends them.
func noticeShots(t *testing.T) []shot {
	t.Helper()
	var out []shot
	now := testNow
	sw, err := notify.New(notify.PG{}, recSender{}, nil, func() time.Time { return now }, notify.Config{BotUsername: "creatorbot"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	base := notify.Candidate{Instance: anInstance, User: "user:1001", Title: "فروشگاه من", Username: "shop_bot", Renewable: true,
		ExpiresAt: now.Add(3 * 24 * time.Hour), GraceUntil: now.Add(6 * 24 * time.Hour), PriceAsset: "TON", PriceMinor: 2_000_000_000}
	for _, n := range []struct{ name, kind string }{
		{"اعلان: 7 روز مانده", notify.KindD7}, {"اعلان: 3 روز مانده", notify.KindD3}, {"اعلان: 1 روز مانده", notify.KindD1},
		{"اعلان: وارد مهلت شد", notify.KindGrace}, {"اعلان: متوقف شد", notify.KindStopped},
	} {
		c := base
		c.Kind = n.kind
		switch n.kind {
		case notify.KindD7:
			c.ExpiresAt, c.GraceUntil = now.Add(7*24*time.Hour), now.Add(10*24*time.Hour)
		case notify.KindD1:
			c.ExpiresAt, c.GraceUntil = now.Add(12*time.Hour), now.Add(3*24*time.Hour+12*time.Hour)
		}
		if n.kind == notify.KindGrace || n.kind == notify.KindStopped {
			c.ExpiresAt, c.GraceUntil = now.Add(-time.Hour), now.Add(2*24*time.Hour)
		}
		sc, kb := sw.Compose(context.Background(), c)
		out = append(out, noticeShot(n.name, sc, kb))
	}
	ts, err := notify.NewTopupSweeper(notify.TopupPG{}, recSender{}, func() time.Time { return now }, notify.TopupConfig{WalletBotUsername: "walletbot"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []struct {
		name string
		c    notify.TopupCandidate
	}{
		{"اعلان شارژ: انجام شد", notify.TopupCandidate{Kind: notify.TopupApproved, Asset: "TON", AmountMinor: 2_500_000_000}},
		{"اعلان شارژ: رد شد", notify.TopupCandidate{Kind: notify.TopupRejected, Asset: "TON", AmountMinor: 1_000_000_000, Note: "واریز پیدا نشد"}},
		{"اعلان شارژ: کمتر از درخواست", notify.TopupCandidate{Kind: notify.TopupUnderpaid, Asset: "TON", AmountMinor: 2_000_000_000, ReceivedMinor: 500_000_000}},
	} {
		sc, kb := ts.Compose(n.c)
		out = append(out, noticeShot(n.name, sc, kb))
	}

	us, err := notify.NewUpgradeSweeper(notify.UpgradePG{}, recSender{}, func() time.Time { return now }, notify.UpgradeConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []struct{ name, kind, state string }{
		{"اعلان نسخه: به‌روز شد", "", ""}, {"اعلان نسخه: رفع اشکال", "fix", ""}, {"اعلان نسخه: امنیتی", "security", ""},
		{"اعلان نسخه: برگشت به قبلی", "not_applied", "rolled_back"}, {"اعلان نسخه: نصب ناتمام", "not_applied", "failed"},
	} {
		c := notify.UpgradeCandidate{Kind: n.kind, State: n.state, Title: "فروشگاه من", Version: "1.2.0"}
		out = append(out, noticeShot(n.name, us.Compose(c), nil))
	}
	vs, err := notify.NewVersionSweeper(notify.VersionPG{}, recSender{}, func() time.Time { return now },
		notify.VersionConfig{BotUsername: "creatorbot"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []struct {
		name string
		c    notify.VersionCandidate
	}{
		{"اعلان نسخه: نسخهٔ تازه", notify.VersionCandidate{Instance: anInstance, Version: "1.2.0", ProductTitle: "Uploader", Notes: "آلبوم‌ها سریع‌تر ارسال می‌شوند."}},
		{"اعلان نسخه: کنار گذاشته شد", notify.VersionCandidate{Instance: anInstance, Version: "1.1.0", ProductTitle: "Uploader", Withdrawn: true, Reason: "ربات هنگام شروع بسته می‌شود."}},
	} {
		sc, kb := vs.Compose(n.c)
		out = append(out, noticeShot(n.name, sc, kb))
	}
	return out
}

// writeBotShots writes the screens as JSON for the design review, when
// BOTSHOTS_DIR asks for it.
func writeBotShots(t *testing.T, plain []shot) {
	t.Helper()
	dir := os.Getenv("BOTSHOTS_DIR")
	if dir == "" {
		return
	}
	rich := append(walk(t, true), noticeShots(t)...)
	if len(rich) != len(plain) {
		t.Fatalf("the rich walk has %d screens, the plain one %d", len(rich), len(plain))
	}
	type btn struct {
		Text  string `json:"text"`
		Style string `json:"style"`
		Kind  string `json:"kind"`
	}
	type screen struct {
		Name string  `json:"name"`
		HTML string  `json:"html"`
		Rich string  `json:"rich"`
		Rows [][]btn `json:"rows"`
	}
	screens := make([]screen, len(plain))
	for i, s := range plain {
		sc := screen{Name: s.Name, HTML: s.Text, Rich: rich[i].Rich, Rows: [][]btn{}}
		for _, row := range s.Rows {
			var out []btn
			for _, b := range row {
				kind := "callback"
				switch {
				case b.URL != "":
					kind = "url"
				case b.Copy != "":
					kind = "copy"
				}
				out = append(out, btn{b.Text, b.Style, kind})
			}
			sc.Rows = append(sc.Rows, out)
		}
		screens[i] = sc
	}
	data, err := json.MarshalIndent(map[string]any{"bot": "کریتور", "screens": screens}, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "creator.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScreensFollowTheGuideAndWriteTheReviewFile(t *testing.T) {
	all := append(walk(t, false), noticeShots(t)...)
	if len(all) < 50 {
		t.Fatalf("only %d screens were captured", len(all))
	}
	for _, s := range all {
		if strings.HasPrefix(s.Name, "اعلان") {
			checkNotice(t, s)
			continue
		}
		checkScreen(t, s)
	}
	writeShots(t, all)
	writeBotShots(t, all)
}

func noticeShot(name string, sc botkit.Screen, kb *tg.InlineKeyboardMarkup) shot {
	b, _ := json.Marshal(map[string]any{"text": sc.HTML(), "reply_markup": kb})
	var p map[string]any
	_ = json.Unmarshal(b, &p)
	s := shotsFrom([]call{{Method: "sendMessage", P: p}})[0]
	s.Name, s.Rich = name, sc.Rich()
	return s
}

// checkNotice is guide §8: one button, a titled message, no Persian digits.
func checkNotice(t *testing.T, s shot) {
	t.Helper()
	if !reTitle.MatchString(s.Text) {
		t.Errorf("[%s] title: %q", s.Name, firstLine(s.Text))
	}
	if l := latinOutsideCode(s.Text); l != "" {
		t.Errorf("[%s] Latin %q in:\n%s", s.Name, l, s.Text)
	}
	if strings.HasPrefix(s.Name, "اعلان نسخه") && len(s.Rows) == 0 {
		return
	}
	if len(s.Rows) != 1 || len(s.Rows[0]) != 1 {
		t.Errorf("[%s] a notice has exactly one button: %+v", s.Name, s.Rows)
	}
}

const bobby int64 = 1003

func realBot(n int) string { return fmt.Sprintf("inst:pur_%024d", n) }

// realBots gives a user bots as the catalogue names them: the plan repeats the
// product's name, and one product is still in English.
func realBots(h *harness, user int64) {
	for n, b := range []creatorv1.Instance{
		{Title: "فیلم‌خانه", Username: "filmkhane_bot", Product: "uploader", ProductTitle: "Uploader", PlanTitle: "Uploader 30 days", Health: "healthy", ExpiresAt: testNow.Add(25 * 24 * time.Hour)},
		{Title: "نت آزاد", Username: "azadnet_bot", Product: "vpn", ProductTitle: "ربات فروش VPN", PlanTitle: "ربات فروش VPN 30 روزه", Health: "healthy", ExpiresAt: testNow.Add(3 * 24 * time.Hour)},
		{Title: "نگهبان گروه", Username: "negahban_bot", Product: "guardian", ProductTitle: "ربات محافظ", PlanTitle: "ربات محافظ 30 روزه", Health: "unhealthy", ExpiresAt: testNow.Add(12 * 24 * time.Hour)},
	} {
		b.ID, b.User, b.Renewable = realBot(n+1), UserRef(user), true
		b.GraceUntil, b.Price = b.ExpiresAt.Add(3*24*time.Hour), creatorv1.Money{Asset: "TON", Minor: 1_000_000_000}
		h.be.insts[b.ID] = b
	}
}

func TestMyBotsSaysEachThingOnceAndInPersian(t *testing.T) {
	h := newHarness(t)
	realBots(h, bobby)
	h.press(bobby, "ib:")
	list, _ := h.screen()
	for _, want := range []string{"3 ربات دارید", "2 ربات به رسیدگی", "ربات آپلودر، 25 روز مانده", "مشکل دارد"} {
		if !strings.Contains(list, want) {
			t.Errorf("list: no %q in\n%s", want, list)
		}
	}
	h.press(bobby, "in:"+realBot(2))
	page, _ := h.screen()
	if strings.Count(page, "ربات فروش VPN") != 1 || !strings.Contains(page, "پلن: 30 روزه") {
		t.Errorf("the product is named twice:\n%s", page)
	}
	h.press(bobby, "in:"+realBot(1))
	if page, _ := h.screen(); strings.Contains(page, "days") || strings.Contains(page, "Uploader") {
		t.Errorf("English in the page:\n%s", page)
	}
}
