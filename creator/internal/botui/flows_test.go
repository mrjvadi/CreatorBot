package botui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

func TestShopShowsProductsAndPlansInPlainWords(t *testing.T) {
	h := newHarness(t)
	h.say(alice, "/start")
	h.wantText("اجارهٔ ربات تلگرام")
	h.press(alice, h.mustBtn("فروشگاه").Data)
	h.press(alice, h.mustBtn("ربات آپلودر").Data)
	txt, _ := h.screen()
	for _, w := range []string{"ماهانه", "2 TON", "1 ماه", "رایگان", "تا 2"} {
		if !strings.Contains(txt, w) {
			t.Errorf("product screen lacks %q:\n%s", w, txt)
		}
	}
	if strings.Contains(txt, "<b>کد</b>") {
		t.Errorf("product description was not escaped:\n%s", txt)
	}
	h.press(alice, "pl:plan-basic")
	h.wantText("دامنهٔ اختصاصی")
	h.mustBtn("خرید ماهانه")
}

func TestFullPurchaseDeletesTokenAndPassesEverythingTheConsoleDoes(t *testing.T) {
	h := newHarness(t)
	h.press(alice, "bu:plan-basic")
	h.wantText("@BotFather")

	h.say(alice, rentedTok)
	if dl := h.tg.of("deleteMessage"); len(dl) != 1 || dl[0].P["message_id"].(float64) != float64(9000+h.upd) {
		t.Fatalf("the token message must be deleted: %+v", dl)
	}
	txt, bs := h.screen()
	for _, w := range []string{"پیام شما همان لحظه پاک شد", "ماهانه", "2 TON", "My &lt;Files&gt;", "@myfiles_bot", "موجودی بعد از خرید: 3 TON"} {
		if !strings.Contains(txt, w) {
			t.Errorf("confirm screen lacks %q:\n%s", w, txt)
		}
	}
	if strings.Contains(txt, rentedTok) {
		t.Fatal("the confirm screen shows the token")
	}
	if h.be.purchaseCount() != 0 {
		t.Fatal("nothing may be bought before confirm")
	}
	confirm, _ := findBtn(bs, "و ساخت ربات")
	if len(confirm.Data) > 64 || strings.Contains(confirm.Data, "AAFake") {
		t.Fatalf("callback data: %q", confirm.Data)
	}

	h.press(alice, confirm.Data)
	if len(h.be.reqs) != 1 {
		t.Fatalf("purchases = %d", len(h.be.reqs))
	}
	r := h.be.reqs[0]
	var settings map[string]string
	_ = json.Unmarshal(r.Settings, &settings)
	if r.User != "user:1001" || r.Plan != "plan-basic" || r.Username != "myfiles_bot" || r.Title != "My <Files>" ||
		settings["bot_token"] != rentedTok || len(settings) != 1 || r.Key == "" {
		t.Fatalf("request = %+v settings=%v", r, settings)
	}
	h.wantText("در حال ساخت…")

	// Provisioning is asynchronous: refresh until done.
	st := h.mustBtn("تازه‌سازی")
	h.press(alice, st.Data)
	h.wantText("در حال ساخت…")
	h.be.setState("pur_000000000000000000000001", "completed", anInstance)
	h.press(alice, st.Data)
	h.wantText("آماده است")
	if b := h.mustBtn("باز کردن ربات"); b.URL != "https://t.me/myfiles_bot" {
		t.Fatalf("open link: %+v", b)
	}
}

func TestTokenNeverStoredInPlaintextOrLogged(t *testing.T) {
	h := newHarness(t)
	h.buyUpToConfirm(alice)
	h.press(alice, h.mustBtn("و ساخت ربات").Data)
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if len(h.store.writes) == 0 {
		t.Fatal("expected some state to be written")
	}
	for _, w := range h.store.writes {
		if strings.Contains(w, rentedTok) || strings.Contains(w, "AAFakeRented") {
			t.Fatalf("plaintext token written to the store: %.120s", w)
		}
	}
	for _, c := range h.tg.all() {
		b, _ := json.Marshal(c.P)
		if strings.Contains(string(b), "AAFakeRented") {
			t.Fatalf("token sent to Telegram in %s", c.Method)
		}
	}
}

func TestBadTokenRefusedBeforeAnythingIsCharged(t *testing.T) {
	h := newHarness(t)
	h.press(alice, "bu:plan-basic")
	h.say(alice, "123456789:AAWrongTokenButTheRightShape_0123456789")
	if len(h.tg.of("deleteMessage")) != 1 {
		t.Fatal("a refused token message must be deleted too")
	}
	h.wantText("تلگرام این توکن را قبول نکرد")
	h.wantText("پاک شد")
	h.wantText("هیچ مبلغی کم نشد")
	if h.be.purchaseCount() != 0 {
		t.Fatal("charged")
	}
	// The flow survives: a right token now works.
	h.say(alice, rentedTok)
	h.mustBtn("و ساخت ربات")
}

func TestMalformedAndNonTextMessagesAreDeletedToo(t *testing.T) {
	h := newHarness(t)
	h.press(alice, "bu:plan-basic")
	h.say(alice, "my token is 123456789:AAFakeRentedBotTokenValue_0123456789abc ok?")
	if len(h.tg.of("deleteMessage")) != 1 {
		t.Fatal("not deleted")
	}
	h.wantText("شبیه توکن ربات نیست")
	if h.chk.calls != 0 {
		t.Fatal("a malformed token must not be sent to Telegram")
	}
}

func TestDeleteFailureIsSaidHonestly(t *testing.T) {
	h := newHarness(t)
	h.tg.delFail = true
	h.buyUpToConfirm(alice)
	h.wantText("نتوانستم پیام شما را پاک کنم")
}

func TestTelegramDownDoesNotChargeAndKeepsFlow(t *testing.T) {
	h := newHarness(t)
	h.chk.err = errors.New("down")
	h.press(alice, "bu:plan-basic")
	h.say(alice, rentedTok)
	h.wantText("نمی‌توانم با تلگرام تماس بگیرم")
	h.chk.err = nil
	h.say(alice, rentedTok)
	h.mustBtn("و ساخت ربات")
}

func TestTokenOutsideAFlowIsStillDeleted(t *testing.T) {
	h := newHarness(t)
	h.say(alice, rentedTok)
	if len(h.tg.of("deleteMessage")) != 1 {
		t.Fatal("not deleted")
	}
	h.wantText("پاک شد")
	if h.chk.calls != 0 || h.be.purchaseCount() != 0 {
		t.Fatal("a token outside a flow must do nothing")
	}
}

func TestExpiredFlowAndExpiredConfirm(t *testing.T) {
	h := newHarness(t)
	h.press(alice, "bu:plan-basic")
	h.clock.add(16 * time.Minute)
	h.say(alice, rentedTok) // the flow is gone: handled as a stray token
	h.wantText("پاک شد")
	if h.chk.calls != 0 {
		t.Fatal("expired flow must not act")
	}

	h.buyUpToConfirm(alice)
	btn := h.mustBtn("و ساخت ربات").Data
	h.clock.add(6 * time.Minute) // confirm buttons live 5 minutes
	h.press(alice, btn)
	if h.be.purchaseCount() != 0 || len(h.alerts()) == 0 {
		t.Fatalf("expired confirm acted: purchases=%d alerts=%v", h.be.purchaseCount(), h.alerts())
	}
}

func TestInsufficientBalanceOffersTopupAndNeverHoldsTheToken(t *testing.T) {
	h := newHarness(t)
	h.be.bal[UserRef(alice)] = ton(1_000_000_000)
	h.buyUpToConfirm(alice)
	h.wantText("موجودی کافی نیست")
	_, bs := h.screen()
	if _, ok := findBtn(bs, "ساخت ربات"); ok {
		t.Fatal("no confirm button without funds")
	}
	b, ok := findBtn(bs, "شارژ")
	if !ok || b.URL != "https://t.me/walletbot?start=topup" {
		t.Fatalf("topup button: %+v", b)
	}
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	for _, w := range h.store.writes {
		if strings.HasPrefix(w, "tok:") {
			t.Fatalf("a confirm token was issued: %.60s", w)
		}
	}
}

func TestTopupButtonHiddenWithoutWalletBotUsername(t *testing.T) {
	h := newHarness(t)
	h.ui.walletBot = ""
	h.be.bal[UserRef(alice)] = ton(0)
	h.buyUpToConfirm(alice)
	_, bs := h.screen()
	for _, b := range bs {
		if b.URL != "" {
			t.Fatalf("unexpected link %+v", b)
		}
	}
}

func TestRefusedAtThePurchaseShowsTopup(t *testing.T) {
	h := newHarness(t)
	h.be.newState, h.be.failure = "refused", "your balance does not cover this purchase"
	h.buyUpToConfirm(alice)
	h.press(alice, h.mustBtn("و ساخت ربات").Data)
	h.wantText("موجودی کافی نیست")
	h.wantText("هیچ مبلغی کم نشد")
	h.mustBtn("شارژ")
}

func TestFailedProvisioningSaysRefunded(t *testing.T) {
	h := newHarness(t)
	h.buyUpToConfirm(alice)
	h.press(alice, h.mustBtn("و ساخت ربات").Data)
	st := h.mustBtn("تازه‌سازی")
	h.be.setState("pur_000000000000000000000001", "failed", "")
	h.press(alice, st.Data)
	h.wantText("به موجودی شما برگشت")
	txt, _ := h.screen()
	if strings.Contains(txt, "internal") {
		t.Fatal("raw failure text leaked")
	}
}

func TestConfirmTwiceBuysOnce(t *testing.T) {
	h := newHarness(t)
	h.buyUpToConfirm(alice)
	d := h.mustBtn("و ساخت ربات").Data
	h.press(alice, d)
	h.press(alice, d)
	if len(h.be.reqs) != 1 || h.be.purchaseCount() != 1 {
		t.Fatalf("requests=%d purchases=%d", len(h.be.reqs), h.be.purchaseCount())
	}
	if len(h.alerts()) == 0 {
		t.Fatal("the second press should be told the request is stale")
	}
}

func TestConfirmByAnotherUserDoesNothingAndOwnerCanStillConfirm(t *testing.T) {
	h := newHarness(t)
	h.buyUpToConfirm(alice)
	d := h.mustBtn("و ساخت ربات").Data
	h.press(mallory, d)
	if h.be.purchaseCount() != 0 {
		t.Fatal("another user's press bought something")
	}
	h.press(alice, d)
	if len(h.be.reqs) != 1 || h.be.reqs[0].User != "user:1001" {
		t.Fatalf("%+v", h.be.reqs)
	}
}

func TestTimeoutThenRetryUsesTheSameKey(t *testing.T) {
	h := newHarness(t)
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeDeadlineExceeded, "no reply")}
	h.buyUpToConfirm(alice)
	d := h.mustBtn("و ساخت ربات").Data
	h.press(alice, d)
	h.wantText("دوباره کم نمی‌شود")
	h.press(alice, d) // the same button
	if len(h.be.reqs) != 2 || h.be.reqs[0].Key != h.be.reqs[1].Key || h.be.reqs[0].Key == "" {
		t.Fatalf("keys: %+v", h.be.reqs)
	}
	if h.be.purchaseCount() != 1 {
		t.Fatalf("purchases = %d", h.be.purchaseCount())
	}
	var s map[string]string
	_ = json.Unmarshal(h.be.reqs[1].Settings, &s)
	if s["bot_token"] != rentedTok {
		t.Fatal("the restored token must still carry the bot token")
	}
	h.wantText("در حال ساخت…")
}

func TestDefiniteRefusalIsHumanizedAndNotRetriable(t *testing.T) {
	h := newHarness(t)
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeFailedPrecondition, "raw internal text").WithReason("purchase_in_flight")}
	h.buyUpToConfirm(alice)
	d := h.mustBtn("و ساخت ربات").Data
	h.press(alice, d)
	txt, _ := h.screen()
	if !strings.Contains(txt, "هنوز در حال انجام است") || strings.Contains(txt, "raw internal text") {
		t.Fatalf("%s", txt)
	}
	h.press(alice, d)
	if len(h.be.reqs) != 1 {
		t.Fatal("a refused request must not be retriable with the same button")
	}
}

func TestBotAlreadyActiveIsExplainedAndNothingIsCharged(t *testing.T) {
	h := newHarness(t)
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeFailedPrecondition, "dup").WithReason(creatorv1.ReasonBotAlreadyActive)}
	h.buyUpToConfirm(alice)
	h.press(alice, h.mustBtn("و ساخت ربات").Data)
	h.wantText("دو بار اجاره نمی‌شود")
	h.wantText("چیزی کم نشد")
}

func TestPriceChangedBetweenScreenAndConfirmBuysNothing(t *testing.T) {
	h := newHarness(t)
	h.buyUpToConfirm(alice)
	d := h.mustBtn("و ساخت ربات").Data
	h.be.mu.Lock()
	h.be.cat.Products[0].Plans[0].Price.Minor = 4_000_000_000
	h.be.mu.Unlock()
	h.press(alice, d)
	if h.be.purchaseCount() != 0 {
		t.Fatal("bought at a different price than shown")
	}
	h.wantText("عوض شد")
}

func TestFreePlanNeedsNoBalance(t *testing.T) {
	h := newHarness(t)
	h.be.bal[UserRef(alice)] = ton(0)
	h.press(alice, "bu:plan-free")
	h.say(alice, rentedTok)
	h.wantText("رایگان")
	h.press(alice, h.mustBtn("ساخت ربات رایگان").Data)
	if len(h.be.reqs) != 1 {
		t.Fatal("free plan not bought")
	}
}

// ── my bots ────────────────────────────────────────────────────────────────

func addInst(h *harness, id string, owner int64) creatorv1.Instance {
	i := creatorv1.Instance{ID: id, User: UserRef(owner), ProductTitle: "ربات آپلودر", PlanTitle: "ماهانه", Title: "فروشگاه من",
		Username: "shop_bot", Health: "healthy", ExpiresAt: testNow.Add(20 * 24 * time.Hour), GraceUntil: testNow.Add(23 * 24 * time.Hour),
		Renewable: true, Price: creatorv1.Money{Asset: "TON", Minor: 2_000_000_000}, PublicURL: "https://shop.bots.example"}
	h.be.insts[id] = i
	return i
}

func TestMyBotsListAndDetail(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	addInst(h, "inst:pur_bbbbbbbbbbbbbbbbbbbbbbbb", mallory)
	h.press(alice, "ib:")
	txt, _ := h.screen()
	if !strings.Contains(txt, "فروشگاه من") || !strings.Contains(txt, "🟢") || !strings.Contains(txt, "20 روز مانده") || strings.Contains(txt, "روشن و آماده") || strings.Contains(txt, "bbbb") {
		t.Fatalf("%s", txt)
	}
	h.press(alice, h.mustBtn("فروشگاه من").Data)
	h.wantText("آیدی: @shop_bot")
	h.wantText("🟢 فعال، 20 روز مانده")
	if txt, _ := h.screen(); strings.Contains(txt, "https://") {
		t.Fatalf("a raw address in the text:\n%s", txt)
	}
	h.mustBtn("کپی آدرس وب")
	panel := h.mustBtn("مدیریت در پنل")
	if panel.URL != "https://panel.example/#/bots/inst:pur_aaaaaaaaaaaaaaaaaaaaaaaa" && !strings.HasPrefix(panel.URL, "https://panel.example/#/bots/") {
		t.Fatalf("panel link %q", panel.URL)
	}
}

func TestOwnershipTheBotAsksAsTheSenderAndShowsTheRefusal(t *testing.T) {
	h := newHarness(t)
	other := "inst:pur_cccccccccccccccccccccccc"
	addInst(h, other, mallory)

	// Alice presses a hand-made button for Mallory's bot.
	for _, data := range []string{"in:" + other, "rn:" + other, "ca:" + other, "rs:" + other} {
		h.press(alice, data)
		h.wantText("این ربات پیدا نشد")
	}
	h.say(alice, "/start bot_pur_cccccccccccccccccccccccc")
	h.wantText("این ربات پیدا نشد")

	h.be.mu.Lock()
	defer h.be.mu.Unlock()
	if len(h.be.seen) == 0 {
		t.Fatal("no daemon calls")
	}
	for _, s := range h.be.seen {
		if !strings.HasSuffix(s, " user:1001") {
			t.Fatalf("the bot asked as someone else or as nobody: %q (all: %v)", s, h.be.seen)
		}
	}
	if len(h.be.renewReqs) != 0 {
		t.Fatal("renew reached the daemon for a foreign bot")
	}
}

func TestRenewConfirmAndKey(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	h.press(alice, "rn:"+anInstance)
	h.wantText("2 TON")
	h.wantText("5 TON")
	d := h.mustBtn("و تمدید").Data
	h.press(alice, d)
	h.press(alice, d)
	if len(h.be.renewReqs) != 1 {
		t.Fatalf("renews = %d", len(h.be.renewReqs))
	}
	r := h.be.renewReqs[0]
	if r.User != "user:1001" || r.Instance != anInstance || r.Key == "" {
		t.Fatalf("%+v", r)
	}
	if len(h.alerts()) == 0 {
		t.Fatal("the second press should be told it is stale")
	}
}

func TestRenewWithoutFundsOffersTopup(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	h.be.bal[UserRef(alice)] = ton(1)
	h.press(alice, "rn:"+anInstance)
	h.wantText("موجودی کافی نیست")
	h.mustBtn("شارژ")
	if _, ok := findBtn(func() []button { _, b := h.screen(); return b }(), "تمدید کن"); ok {
		t.Fatal("confirm offered without funds")
	}
}

func TestRenewTimeoutRetrySameKey(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeDeadlineExceeded, "x")}
	h.press(alice, "rn:"+anInstance)
	d := h.mustBtn("و تمدید").Data
	h.press(alice, d)
	h.press(alice, d)
	if len(h.be.renewReqs) != 2 || h.be.renewReqs[0].Key != h.be.renewReqs[1].Key {
		t.Fatalf("%+v", h.be.renewReqs)
	}
}

func TestCancelAndResumeAutoRenewal(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	h.press(alice, "in:"+anInstance)
	h.press(alice, h.mustBtn("خاموش کردن").Data)
	h.wantText("خاموش کردن تمدید خودکار")
	if h.be.insts[anInstance].Cancelled {
		t.Fatal("cancelled before confirm")
	}
	d := h.mustBtn("خاموش کردن").Data
	h.press(alice, d)
	if !h.be.insts[anInstance].Cancelled {
		t.Fatal("not cancelled")
	}
	h.mustBtn("روشن کردن تمدید خودکار")
	h.press(alice, d) // a second press of the same confirm
	h.press(alice, h.mustBtn("روشن کردن").Data)
	h.press(alice, h.mustBtn("روشن کردن").Data)
	if h.be.insts[anInstance].Cancelled {
		t.Fatal("not resumed")
	}
}

func TestExpiryWordsAndHomeWarning(t *testing.T) {
	h := newHarness(t)
	i := addInst(h, anInstance, alice)
	i.ExpiresAt = testNow.Add(3 * 24 * time.Hour)
	h.be.insts[anInstance] = i
	h.say(alice, "/start")
	h.wantText("«فروشگاه من»: فعال، 3 روز مانده")
	h.press(alice, "in:"+anInstance)
	h.wantText("3 روز مانده")
	i.ExpiresAt, i.GraceUntil = testNow.Add(-time.Hour), testNow.Add(48*time.Hour)
	h.be.insts[anInstance] = i
	h.press(alice, "in:"+anInstance)
	h.wantText("2 روز دیگر متوقف می‌شود")
	h.wantText("همین حالا تمدیدش کنید")
}

// ── purchases, wallet, links ───────────────────────────────────────────────

func TestPurchasesPaged(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < 7; i++ {
		h.be.Purchase(context.Background(), creatorv1.PurchaseRequest{User: UserRef(alice), Plan: "plan-basic", Key: string(rune('a' + i)), Title: "t", Username: "u_bot"})
	}
	h.be.Purchase(context.Background(), creatorv1.PurchaseRequest{User: UserRef(mallory), Plan: "plan-basic", Key: "z"})
	h.press(alice, "pu:0")
	h.wantText("صفحهٔ 1 از 2")
	h.press(alice, h.mustBtn("بعدی").Data)
	h.wantText("صفحهٔ 2 از 2")
	txt, _ := h.screen()
	if strings.Count(txt, "ربات آپلودر، ماهانه") != 2 {
		t.Fatalf("page 2 should list 2 of alice's 7:\n%s", txt)
	}
	h.press(alice, "pu:99")
	h.wantText("صفحهٔ 2 از 2")
}

func TestWalletScreen(t *testing.T) {
	h := newHarness(t)
	h.press(alice, "wl:")
	h.wantText("5 TON")
	if b := h.mustBtn("شارژ"); b.URL != "https://t.me/walletbot?start=topup" {
		t.Fatal(b.URL)
	}
	h.mustBtn("کیف پول")
}

func TestDeepLinksOnlyNavigate(t *testing.T) {
	h := newHarness(t)
	h.say(alice, "/start buy_plan-basic")
	h.wantText("ماهانه")
	h.mustBtn("خرید")
	if h.be.purchaseCount() != 0 {
		t.Fatal("a link bought something")
	}
	h.say(alice, "/start buy_nope")
	h.wantText("پیدا نشد")
	addInst(h, anInstance, alice)
	h.say(alice, "/start bot_pur_aaaaaaaaaaaaaaaaaaaaaaaa")
	h.wantText("shop_bot")
	n := h.tg.count()
	h.say(alice, "/start buy_bad payload!")
	if h.be.purchaseCount() != 0 || h.tg.count() == n {
		t.Fatal("an invalid payload should fall back to the menu without acting")
	}
	h.wantText("اجارهٔ ربات تلگرام")
}

func TestEveryErrorReasonAndCodeHasAMessage(t *testing.T) {
	tbl := errTable()
	for _, k := range []string{"not_for_sale", "purchase_in_flight", "not_renewable", "term_over",
		"invalid_argument", "not_found", "unauthenticated", "permission_denied", "failed_precondition", "conflict",
		"resource_exhausted", "unavailable", "deadline_exceeded", "internal", ""} {
		if tbl[k] == "" {
			t.Errorf("no message for %q", k)
		}
	}
}

func TestListShowsGraceInOrangeAndRelativeExpiry(t *testing.T) {
	h := newHarness(t)
	i := addInst(h, anInstance, alice)
	i.ExpiresAt, i.GraceUntil = testNow.Add(-time.Hour), testNow.Add(48*time.Hour)
	h.be.insts[anInstance] = i
	h.press(alice, "ib:")
	h.wantText("🟠")
	h.wantText("2 روز دیگر متوقف می‌شود")
}

func TestOldAndUnknownButtonsAnswerPolitelyAndShowTheMenu(t *testing.T) {
	h := newHarness(t)
	for _, d := range []string{"zz:old", "legacy_button", "x"} {
		h.press(alice, d)
		h.wantText("اجارهٔ ربات تلگرام")
		if a := h.alerts(); len(a) == 0 || !strings.Contains(a[len(a)-1], "قدیمی است") {
			t.Fatalf("%q: alerts %v", d, a)
		}
	}
	// copy buttons without a value do nothing and say nothing
	n := h.tg.count()
	h.press(alice, "noop")
	if got := h.tg.count(); got != n+1 { // only the empty answerCallbackQuery
		t.Fatalf("noop sent %d calls", got-n)
	}
}

func TestHelpCancelAndCommands(t *testing.T) {
	h := newHarness(t)
	h.say(alice, "/help")
	h.wantText("راهنما")
	h.mustBtn("فروشگاه")
	h.press(alice, "bu:plan-basic")
	h.say(alice, "/cancel")
	h.wantText("لغو شد")
	h.say(alice, rentedTok) // the flow is gone: a stray token is deleted, nothing is bought
	if h.chk.calls != 0 {
		t.Fatal("flow survived /cancel")
	}
}

func TestCrossBotRowAndPrimaryRule(t *testing.T) {
	h := newHarness(t)
	h.say(alice, "/start")
	if b := h.mustBtn("کیف پول"); b.URL != "https://t.me/walletbot" {
		t.Fatal(b)
	}
	if b := h.mustBtn("تبلیغات"); b.URL != "https://t.me/adsbot" {
		t.Fatal(b)
	}
	h.ui.adsBot, h.ui.walletBot = "", ""
	h.say(alice, "/start")
	_, bs := h.screen()
	for _, b := range bs {
		if b.URL != "" {
			t.Fatalf("a link without a username: %+v", b)
		}
	}
}

// The confirm message becomes the result: the receipt (plan and amount, no
// pay button left) and the state are one message.
func TestConfirmAnswersAtOnceAndBecomesTheReceipt(t *testing.T) {
	h := newHarness(t)
	h.buyUpToConfirm(alice)
	d := h.mustBtn("و ساخت ربات").Data
	before := len(h.tg.of("sendMessage"))
	h.press(alice, d)
	if a := h.alerts(); len(a) == 0 || a[len(a)-1] != "در حال ثبت…" {
		t.Fatalf("toast: %v", a)
	}
	if len(h.tg.of("sendMessage")) != before {
		t.Fatal("the result must not be a second message")
	}
	edits := h.tg.of("editMessageText")
	txt, _ := edits[len(edits)-1].P["text"].(string)
	if !strings.Contains(txt, "2 TON") || !strings.Contains(txt, "ربات آپلودر، ماهانه") || !strings.Contains(txt, "در حال ساخت") {
		t.Fatalf("the confirm message must become the receipt: %q", txt)
	}
	for _, b := range buttonsOf(edits[len(edits)-1].P) {
		if b.Data == d {
			t.Fatal("the pay button stayed")
		}
	}
}

func TestRefusalHasButtons(t *testing.T) {
	h := newHarness(t)
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeFailedPrecondition, "dup").WithReason(creatorv1.ReasonBotAlreadyActive)}
	h.buyUpToConfirm(alice)
	h.press(alice, h.mustBtn("و ساخت ربات").Data)
	h.mustBtn("ربات‌های من")
	h.mustBtn("فروشگاه")
	h.wantText("کد پیگیری:")
}

func TestAutoRenewLineIsHonest(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	h.press(alice, "in:"+anInstance)
	h.wantText("تمدید خودکار: فعلاً انجام نمی‌شود")
	h.ui.autoRenew = true
	h.press(alice, "in:"+anInstance)
	h.wantText("تمدید خودکار: روشن")
	if txt, _ := h.screen(); strings.Contains(txt, "فعلاً") {
		t.Fatal(txt)
	}
}
