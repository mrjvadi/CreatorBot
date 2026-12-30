package botui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

const alice, bob = int64(1001), int64(2002)

// newCampaignTo walks the wizard up to the confirm screen and returns it.
func newCampaignTo(h *harness, user int64, n *int) sent {
	h.press(user, "nj")
	*n++
	h.wait(user, *n)
	h.send(user, &tg.Message{Text: "پست", ForwardFromChat: &tg.Chat{ID: -100777, Type: "channel", Title: "کانال <من>"}})
	*n++
	s := h.wait(user, *n)
	has(t0, s, "کانال &lt;من&gt;")
	h.press(user, button(t0, s, "همین باشد"))
	*n++
	h.wait(user, *n)
	h.say(user, "۰٫۵")
	*n++
	return h.wait(user, *n)
}

var t0 *testing.T

func TestNewCampaignEndToEnd(t *testing.T) {
	t0 = t
	h := start(t)
	n := 0
	conf := newCampaignTo(h, alice, &n)
	has(t, conf, "0.5 TON", "-100777", "خودکار ساخته می‌شود", "چیزی از موجودی شما کم نمی‌شود", "&lt;من&gt;")
	ok := button(t, conf, "ثبت")
	h.press(alice, ok)
	h.press(alice, ok) // second press of a spent token
	h.wait(alice, n+2)
	if len(h.ads.creates) != 1 {
		t.Fatalf("creates = %d", len(h.ads.creates))
	}
	c := h.ads.creates[0]
	if c.User != "user:1001" || c.ChatID != -100777 || c.PricePer100 != money(500_000_000) || c.Key == "" || c.JoinURL != "" {
		t.Fatalf("%+v", c)
	}
}

func TestNewCampaignInputValidation(t *testing.T) {
	t0 = t
	h := start(t)
	h.press(alice, "nj")
	h.wait(alice, 1)
	h.say(alice, "123") // a person, not a channel
	has(t, h.wait(alice, 2), "منفی")
	h.say(alice, "-1005")
	h.wait(alice, 3)
	h.say(alice, "عنوان")
	h.wait(alice, 4)
	for i, bad := range []string{"-1", "0", "1,5", "abc", "0.0000000001"} {
		h.say(alice, bad)
		has(t, h.wait(alice, 5+i), "قیمت را با عدد بنویسید")
	}
	if len(h.ads.creates) != 0 {
		t.Fatal("something was created from bad input")
	}
}

func TestConfirmByAnotherUserDoesNothingAndKeepsOwnersButton(t *testing.T) {
	t0 = t
	h := start(t)
	n := 0
	ok := button(t, newCampaignTo(h, alice, &n), "ثبت")
	h.press(bob, ok)
	has(t, h.wait(bob, 1), "منقضی")
	if len(h.ads.creates) != 0 {
		t.Fatal("bob confirmed alice's campaign")
	}
	h.press(alice, ok)
	h.wait(alice, n+1)
	if len(h.ads.creates) != 1 || h.ads.creates[0].User != "user:1001" {
		t.Fatalf("%+v", h.ads.creates)
	}
}

func TestExpiredConfirmAndExpiredFlow(t *testing.T) {
	t0 = t
	h := start(t)
	h.press(alice, "nok:neverissued")
	has(t, h.wait(alice, 1), "منقضی")
	h.press(alice, "nt") // title shortcut with no flow
	h.wait(alice, 2)
	if len(h.ads.creates)+len(h.ads.funds)+len(h.ads.deletes) != 0 {
		t.Fatal("stale button acted")
	}
}

func TestTimeoutThenRetryUsesTheSameKey(t *testing.T) {
	t0 = t
	h := start(t)
	h.ads.createErrs = []error{timeoutErr(), nil}
	n := 0
	ok := button(t, newCampaignTo(h, alice, &n), "ثبت")
	h.press(alice, ok)
	n++
	has(t, h.wait(alice, n), "دو بار انجام نمی‌شود")
	h.press(alice, ok)
	n++
	h.wait(alice, n)
	if len(h.ads.creates) != 2 || h.ads.creates[0].Key != h.ads.creates[1].Key {
		t.Fatalf("keys differ: %+v", h.ads.creates)
	}
	if len(h.ads.camps["user:1001"]) != 1 {
		t.Fatal("not exactly one campaign")
	}
}

func TestDefiniteRefusalIsNotRetried(t *testing.T) {
	t0 = t
	h := start(t)
	h.ads.createErrs = []error{errorsv1.New(errorsv1.CodeConflict, "dup")}
	n := 0
	ok := button(t, newCampaignTo(h, alice, &n), "ثبت")
	h.press(alice, ok)
	n++
	has(t, h.wait(alice, n), "قبلاً")
	h.press(alice, ok)
	n++
	has(t, h.wait(alice, n), "منقضی")
	if len(h.ads.creates) != 1 {
		t.Fatal("retried after a refusal")
	}
}

func seed(h *harness, user string, c adsv1.Campaign) adsv1.Campaign {
	c.Advertiser = user
	for _, m := range []*adsv1.Money{&c.Budget, &c.Spent, &c.Refunded} {
		m.Asset = "TON"
	}
	c.PricePer100 = money(100_000_000)
	h.ads.put(user, c)
	return c
}

func TestMyCampaignsAndDetail(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "فعال <b>", State: adsv1.StateActive, Budget: money(5_000_000_000), Spent: money(1_000_000_000), Refunded: money(500_000_000), Joined: 7, Members: 4})
	seed(h, "user:2002", adsv1.Campaign{ID: 6, Title: "مال بابک", State: adsv1.StateActive})
	h.press(alice, "list:0")
	s := h.wait(alice, 1)
	has(t, s, "فعال &lt;b&gt;", "فعال", "خرج‌شده: 1 از 5 TON", "عضو: 7 (داخل: 4)")
	if strings.Contains(s.Text, "بابک") {
		t.Fatal("another user's campaign listed")
	}
	h.press(alice, button(t, s, "فعال"))
	d := h.wait(alice, 2)
	has(t, d, "مانده از بودجه: 3.5 TON", "برگشته به کیف پول: 0.5 TON", "▰▱▱▱▱▱▱▱ 20%")
	button(t, d, "توقف")
	button(t, d, "شارژ")
	button(t, d, "حذف")
	// not yours is not found, and nothing is offered
	h.press(alice, "c:6")
	has(t, h.wait(alice, 3), "پیدا نشد")
	h.press(alice, "dl:6")
	has(t, h.wait(alice, 4), "پیدا نشد")
}

func TestRejectedAndPendingOffer(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "رد", State: adsv1.StateRejected, Note: "<x>"})
	h.press(alice, "c:5")
	s := h.wait(alice, 1)
	has(t, s, "رد شده", "&lt;x&gt;")
	for _, l := range []string{"شارژ", "حذف", "توقف"} {
		if strings.Contains(s.Kb, l) {
			t.Errorf("rejected campaign offers %q", l)
		}
	}
	h.press(alice, "fd:5")
	has(t, h.wait(alice, 2), "بودجه نمی‌پذیرد")
}

func TestFundFlow(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Budget: money(1_000_000_000)})
	h.press(alice, "fd:5")
	h.wait(alice, 1)
	h.say(alice, "2.5")
	s := h.wait(alice, 2)
	has(t, s, "1 TON\u200f ← <b>3.5 TON</b>", "10 TON\u200f ← <b>7.5 TON</b>")
	ok := button(t, s, "✅ شارژ")
	h.press(alice, ok)
	h.press(alice, ok)
	has(t, h.wait(alice, 4), "منقضی")
	if len(h.ads.funds) != 1 || h.ads.funds[0].Amount.Minor != 2_500_000_000 || h.ads.funds[0].Key == "" || h.ads.funds[0].User != "user:1001" {
		t.Fatalf("%+v", h.ads.funds)
	}
}

func TestFundInsufficientBalanceGivesWalletLink(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive})
	h.press(alice, "fd:5")
	h.wait(alice, 1)
	h.say(alice, "50")
	s := h.wait(alice, 2)
	has(t, s, "کافی نیست", "50 TON", "10 TON", "کمبود: <b>40 TON</b>")
	if l := button(t, s, "شارژ کیف پول"); l != "https://t.me/walletbot_bot?start=topup" {
		t.Fatal(l)
	}
	if len(h.ads.funds) != 0 {
		t.Fatal("funded without balance")
	}
}

func TestFundRefusedByServiceInsufficientFunds(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive})
	h.ads.fundErr = errorsv1.New(errorsv1.CodeFailedPrecondition, "x").WithReason("insufficient_funds")
	h.press(alice, "fd:5")
	h.wait(alice, 1)
	h.say(alice, "1")
	h.press(alice, button(t, h.wait(alice, 2), "✅ شارژ"))
	s := h.wait(alice, 3)
	has(t, s, "کافی نیست", "چیزی کم نشد")
	button(t, s, "شارژ کیف پول")
}

func TestFundTimeoutRetryKeepsKey(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive})
	h.ads.fundErr = timeoutErr()
	h.press(alice, "fd:5")
	h.wait(alice, 1)
	h.say(alice, "1")
	ok := button(t, h.wait(alice, 2), "✅ شارژ")
	h.press(alice, ok)
	has(t, h.wait(alice, 3), "دو بار انجام نمی‌شود")
	h.ads.mu.Lock()
	h.ads.fundErr = nil
	h.ads.mu.Unlock()
	h.press(alice, ok)
	h.wait(alice, 4)
	if len(h.ads.funds) != 2 || h.ads.funds[0].Key != h.ads.funds[1].Key {
		t.Fatalf("%+v", h.ads.funds)
	}
}

func TestPauseAndResume(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Budget: money(1_000_000_000)})
	h.press(alice, "ps:5")
	ok := button(t, h.wait(alice, 1), "توقف کمپین")
	h.press(alice, ok)
	h.press(alice, ok)
	h.wait(alice, 3)
	has(t, h.tg.texts(alice)[1], "متوقف")
	if len(h.ads.pauses) != 1 {
		t.Fatalf("pauses = %d", len(h.ads.pauses))
	}
	h.press(alice, "ps:5")
	button(t, h.wait(alice, 4), "ادامهٔ کمپین")
}

func TestPauseDoesNotFlipBackWhenStateChanged(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive})
	h.press(alice, "ps:5")
	ok := button(t, h.wait(alice, 1), "توقف کمپین")
	h.ads.mu.Lock()
	h.ads.camps["user:1001"][0].State = adsv1.StatePaused // already paused elsewhere
	h.ads.mu.Unlock()
	h.press(alice, ok)
	has(t, h.wait(alice, 2), "عوض شده")
	if len(h.ads.pauses) != 0 {
		t.Fatal("toggled a campaign whose state had changed")
	}
}

func TestDeleteShowsRefundAndRunsOnce(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Budget: money(5_000_000_000), Spent: money(1_500_000_000)})
	h.press(alice, "dl:5")
	s := h.wait(alice, 1)
	has(t, s, "<b>3.5 TON</b> به کیف پول", "1.5 TON", "تسویه")
	ok := button(t, s, "حذف کمپین")
	h.press(alice, ok)
	h.press(alice, ok)
	h.wait(alice, 3)
	has(t, h.tg.texts(alice)[1], "3.5 TON به کیف پول شما برگشت")
	if len(h.ads.deletes) != 1 {
		t.Fatalf("deletes = %d", len(h.ads.deletes))
	}
}

func TestDeleteWithNothingLeftSaysSo(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateExhausted, Budget: money(1_000_000_000), Spent: money(1_000_000_000)})
	h.press(alice, "dl:5")
	has(t, h.wait(alice, 1), "چیزی برای برگشت به کیف پول نمانده")
}

func TestDeleteByOtherUserTokenRefused(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Budget: money(1_000_000_000)})
	h.press(alice, "dl:5")
	ok := button(t, h.wait(alice, 1), "حذف کمپین")
	h.press(bob, ok)
	has(t, h.wait(bob, 1), "منقضی")
	if len(h.ads.deletes) != 0 {
		t.Fatal("bob deleted alice's campaign")
	}
}

func TestBalanceAndErrorsAreHumanized(t *testing.T) {
	t0 = t
	h := start(t)
	h.say(alice, "/balance")
	s := h.wait(alice, 1)
	has(t, s, "10 TON")
	if l := button(t, s, "شارژ"); !strings.HasPrefix(l, "https://t.me/walletbot_bot") {
		t.Fatal(l)
	}
	// every code in the table answers with its own text and an id, never raw
	tab := ErrTable()
	for _, code := range []errorsv1.Code{errorsv1.CodeInvalidArgument, errorsv1.CodeNotFound, errorsv1.CodeConflict, errorsv1.CodeFailedPrecondition,
		errorsv1.CodePermissionDenied, errorsv1.CodeUnauthenticated, errorsv1.CodeUnavailable, errorsv1.CodeDeadlineExceeded, errorsv1.CodeInternal} {
		if tab[string(code)] == "" {
			t.Errorf("no text for %s", code)
		}
	}
	for _, r := range []string{"insufficient_funds", "wrong_state", "not_pending"} {
		if tab[r] == "" {
			t.Errorf("no text for %s", r)
		}
	}
}

func TestCancelAndStaleText(t *testing.T) {
	t0 = t
	h := start(t)
	h.press(alice, "nj")
	h.wait(alice, 1)
	h.say(alice, "/cancel")
	has(t, h.wait(alice, 2), "لغو شد")
	h.say(alice, "-100") // flow is gone: this is just text now
	has(t, h.wait(alice, 3), "تبلیغات")
	if len(h.ads.creates) != 0 {
		t.Fatal("created")
	}
}

func TestPublicChannelByUsernameNeedsNoLink(t *testing.T) {
	t0 = t
	h := start(t)
	h.press(alice, "nj")
	h.wait(alice, 1)
	h.say(alice, "https://t.me/pubchan")
	h.press(alice, button(t, h.wait(alice, 2), "همین باشد"))
	has(t, h.wait(alice, 3), "لینک عضویت را خودمان")
	h.say(alice, "1")
	conf := h.wait(alice, 4)
	has(t, conf, "-100555", "خودکار ساخته می‌شود", "1 TON")
	h.press(alice, button(t, conf, "ثبت"))
	h.wait(alice, 5)
	if len(h.ads.creates) != 1 || h.ads.creates[0].ChatID != -100555 || h.ads.creates[0].JoinURL != "" {
		t.Fatalf("%+v", h.ads.creates)
	}
}

func TestUnresolvableChannelRefs(t *testing.T) {
	t0 = t
	h := start(t)
	h.press(alice, "nj")
	h.wait(alice, 1)
	for i, in := range []string{"@nosuchchan", "@somegroup", "https://t.me/+invite", "123456", "@a"} {
		h.say(alice, in)
		h.wait(alice, 2+i)
	}
	has(t, h.tg.texts(alice)[1], "پیدا نشد")
	has(t, h.tg.texts(alice)[2], "پیدا نشد")
	has(t, h.tg.texts(alice)[3], "درست نیست")
	has(t, h.tg.texts(alice)[4], "منفی")
	has(t, h.tg.texts(alice)[5], "درست نیست")
}

func TestBalanceShowsSpendableOnceAndNamesCreditInPersian(t *testing.T) {
	t0 = t
	h := start(t)
	h.say(alice, "/balance")
	s := h.wait(alice, 1)
	has(t, s, "قابل خرج: <b>10 TON</b>")
	if strings.Count(s.Text, "10 TON") != 1 || strings.Contains(s.Text, "CREDIT") || strings.Contains(s.Text, "اعتبار داخلی") {
		t.Fatalf("zero credit must not be listed, spendable once:\n%s", s.Text)
	}
	h.ads.credit = 3_000_000_000
	h.say(bob, "/balance")
	s = h.wait(bob, 1)
	has(t, s, "قابل خرج: <b>10 TON</b>", "اعتبار داخلی: 3", "برداشت یا انتقال ندارد")
	if strings.Contains(s.Text, "CREDIT") || strings.Count(s.Text, "10 TON") != 1 {
		t.Fatalf("\n%s", s.Text)
	}
}

var (
	latinWord = regexp.MustCompile(`\b[A-Za-z]{2,}\b`)
	codeSpan  = regexp.MustCompile(`(?s)<code>.*?</code>`)
	tagSpan   = regexp.MustCompile(`<[^>]*>`)
	linkOrAt  = regexp.MustCompile(`https?://\S+|@\w+|\bt\.me/\S+`)
	tonWord   = regexp.MustCompile(`\bTON\b`)
)

func stripLatinAllowed(s string) string {
	s = codeSpan.ReplaceAllString(s, " ")
	s = tagSpan.ReplaceAllString(s, " ")
	s = linkOrAt.ReplaceAllString(s, " ")
	return tonWord.ReplaceAllString(s, " ")
}

// Every user-facing string is Persian: no Latin word except TON, @usernames,
// links and code spans (the owner's rule; same test as walletbot).
func TestNoLatinWordsInAnyScreen(t *testing.T) {
	t0 = t
	h := start(t)
	h.ads.credit = 1_000_000_000
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Budget: money(1_000_000_000)})
	seed(h, "user:1001", adsv1.Campaign{ID: 6, Title: "ب", State: adsv1.StatePending})
	pause := func() { time.Sleep(80 * time.Millisecond) }
	for _, cmd := range []string{"/start", "/help", "/balance", "/campaigns", "/new", "/cancel"} {
		h.say(alice, cmd)
		pause()
	}
	for _, d := range []string{"menu", "help", "bal", "list:0", "c:5", "c:6", "fd:5", "x", "ps:5", "x", "dl:5", "x"} {
		h.press(alice, d)
		pause()
	}
	// a wizard run, an over-budget fund and a rejected input
	h.press(alice, "nj")
	pause()
	h.send(alice, &tg.Message{Text: "پست", ForwardFromChat: &tg.Chat{ID: -100777, Type: "channel", Title: "کانال"}})
	pause()
	h.say(alice, "abc")
	pause()
	h.press(alice, "fd:5")
	pause()
	h.say(alice, "999")
	pause()
	h.say(alice, "x")
	pause()

	outs := h.tg.texts(alice)
	if len(outs) < 15 {
		t.Fatalf("only %d screens were reached", len(outs))
	}
	for _, text := range ErrTable() {
		if m := latinWord.FindString(stripLatinAllowed(text)); m != "" {
			t.Errorf("Latin word %q in error text: %s", m, text)
		}
	}
	for i, o := range outs {
		checkScreen(t, fmt.Sprintf("screen %d", i), o.Text, o.Kb)
	}
}

func TestOldButtonStillAnswers(t *testing.T) {
	t0 = t
	h := start(t)
	h.press(alice, "somethingold:7")
	s := h.wait(alice, 1)
	has(t, s, "قدیمی است", "منو")
	button(t, s, "کمپین جدید")
}

func TestStartDeepLinks(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Budget: money(1_000_000_000)})
	h.say(alice, "/start c5")
	has(t, h.wait(alice, 1), "🟢 در حال اجرا")
	h.say(alice, "/start f5")
	has(t, h.wait(alice, 2), "شارژ بودجه", "چقدر اضافه شود")
	h.say(alice, "/start c999")
	has(t, h.wait(alice, 3), "پیدا نشد")
	h.say(bob, "/start c5") // another person's campaign is simply not found
	has(t, h.wait(bob, 1), "پیدا نشد")
	h.say(alice, "/start new")
	has(t, h.wait(alice, 4), "کمپین شما چه نوعی باشد")
}

func TestReportScreens(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Joined: 3, Budget: money(1_000_000_000)})
	h.press(alice, "rp:5")
	has(t, h.wait(alice, 1), "گزارش", "J7K2QXAB", "عضو شده</b> · 3")
	h.say(bob, "/start r_J7K2QXAB") // anyone, while shared
	has(t, h.wait(bob, 1), "shared &lt;one&gt;", "رسیدن به زمان پایان", "عضو شده</b> · 7")
	h.say(bob, "/start r_NOPE2345")
	has(t, h.wait(bob, 2), "در دسترس نیست")
}

func TestWizardStepCounterAndMoneyToasts(t *testing.T) {
	t0 = t
	h := start(t)
	n := 0
	conf := newCampaignTo(h, alice, &n)
	for i, w := range []string{"مرحلهٔ 1 از 3", "مرحلهٔ 2 از 3", "مرحلهٔ 3 از 3"} {
		has(t, h.tg.texts(alice)[i], w)
	}
	has(t, h.tg.texts(alice)[2], "فقط برای عضوی می‌پردازید که در کانال می‌ماند")
	ok := button(t, conf, "ثبت برای بررسی")
	h.press(alice, ok)
	h.wait(alice, n+1)
	if got := h.tg.toasts(alice); len(got) != 1 || got[0] != workingToast {
		t.Fatalf("toasts = %v", got)
	}
}

func TestProgressBar(t *testing.T) {
	for _, c := range []struct {
		spent, budget int64
		want          string
	}{
		{0, 5, "▱▱▱▱▱▱▱▱ 0%"}, {2, 5, "▰▰▰▱▱▱▱▱ 40%"}, {5, 5, "▰▰▰▰▰▰▰▰ 100%"}, {9, 5, "▰▰▰▰▰▰▰▰ 100%"},
	} {
		if got := progressBar(c.spent, c.budget); got != c.want {
			t.Errorf("progressBar(%d,%d) = %q, want %q", c.spent, c.budget, got, c.want)
		}
	}
	if progressBar(1, 0) != "" {
		t.Error("no budget, no bar")
	}
}

func TestDeleteConfirmIsDangerAndStatesTheRefund(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Budget: money(5_000_000_000), Spent: money(1_000_000_000)})
	h.press(alice, "dl:5")
	s := h.wait(alice, 1)
	has(t, s, "<b>4 TON</b> به کیف پول شما برمی‌گردد", "1 TON", "برنمی‌گردد")
	if !regexp.MustCompile(`"style":"danger","text":"🗑 حذف کمپین و برگشت 4 TON"`).MatchString(s.Kb) {
		t.Fatalf("not a danger button: %s", s.Kb)
	}
}
