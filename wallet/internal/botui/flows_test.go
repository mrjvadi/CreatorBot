package botui

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

func ton(n int64) moneyv1.Amount { return moneyv1.MustNew("TON", n) }

// ── menu, balance, statement ───────────────────────────────────────────────

func TestMenuAndLinks(t *testing.T) {
	r := newRig(t, Config{CreatorURL: "https://t.me/creatorbot"})
	o := r.step(1, func() { r.text(alice, "/start") })
	has(t, o[0].Markup, "m:bal", "st:0", "m:topup", "m:send", "m:wd", "https://t.me/creatorbot")
	lacks(t, o[0].Markup, "adsbot")
}

func TestBalanceSeparatesTONFromCredit(t *testing.T) {
	r := newRig(t, Config{})
	o := r.step(1, func() { r.press(alice, "m:bal") })
	has(t, o[0].Text, "موجودی: <b>1.5 TON</b>", "اعتبار داخلی: 2</blockquote>", "داخل همین پلتفرم", "قابل برداشت: 1.5 TON")
	lacks(t, o[0].Text, "<code>")
	if !o[0].Edit {
		t.Error("navigation should edit the message")
	}
}

func TestStatementPagedAndReadable(t *testing.T) {
	r := newRig(t, Config{})
	at := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	r.be.statement = func(u, before int64, limit int) (walletv1.StatementReply, error) {
		if u != alice {
			t.Errorf("statement for %d", u)
		}
		if before == 0 {
			return walletv1.StatementReply{NextBefore: 41, Entries: []walletv1.StatementEntry{
				{Seq: 50, Reason: "p2p", Amount: ton(5e8), Counterparty: "user:777:TON", At: at},
				{Seq: 49, Reason: "p2p", Amount: ton(-2e8), Counterparty: "user:888:TON", At: at},
				{Seq: 48, Reason: "topup", Amount: ton(3e9), At: at},
				{Seq: 47, Reason: "purchase", Amount: moneyv1.MustNew("CREDIT", -1e9), At: at},
				{Seq: 46, Reason: "withdraw.hold", Amount: ton(-2e9), At: at},
				{Seq: 45, Reason: "withdraw.release", Amount: ton(2e9), At: at},
				{Seq: 44, Reason: "creator.refund", Amount: ton(1e9), At: at},
				{Seq: 43, Reason: "weird.internal.thing", Amount: ton(-1), At: at},
			}}, nil
		}
		return walletv1.StatementReply{Entries: []walletv1.StatementEntry{{Seq: 40, Reason: "topup", Amount: ton(1e9), At: at}}}, nil
	}
	o := r.step(1, func() { r.press(alice, "st:0") })
	has(t, o[0].Text, "از کاربر 777 · دریافت", "به کاربر 888 · پرداخت", "شارژ کیف پول", "خرید ربات",
		"دریافت 0.5 TON", "پرداخت 0.2 TON", "پرداخت 1 اعتبار", "<b>3 ساعت پیش</b> · ", "درخواست برداشت", "برگشت برداشت", "صفحهٔ 1")
	// a bare sign next to digits is drawn on the wrong side in an RTL line
	lacks(t, o[0].Text, "weird.internal", "p2p", "واریز 0", "برداشت 1 اعتبار", "-0", "+0", "-1", "+1", "-0", "+0")
	has(t, o[0].Markup, "st:41:2", "◀ صفحهٔ بعد")
	// next is the left button (first in the row), the way back to page one the right
	if rows := parseButtonRows(t, o[0].Markup); len(rows[0]) != 1 || !strings.HasSuffix(rows[0][0].Text, "صفحهٔ بعد") {
		t.Errorf("first page row: %+v", rows[0])
	}
	o = r.step(1, func() { r.press(alice, "st:41:2") })
	has(t, o[0].Text, "شارژ کیف پول", "صفحهٔ 2")
	if rows := parseButtonRows(t, o[0].Markup); len(rows[0]) != 1 || rows[0][0].Text != "▶ صفحهٔ اول" {
		t.Errorf("last page row: %+v", rows[0])
	}
	// an older button without the page number still answers, with no page line
	o = r.step(1, func() { r.press(alice, "st:41") })
	lacks(t, o[0].Text, "صفحهٔ")
	has(t, o[0].Markup, "st:0")
	lacks(t, o[0].Markup, `"st:4`)
}

func TestStatementEmptyAndError(t *testing.T) {
	r := newRig(t, Config{})
	r.be.statement = func(int64, int64, int) (walletv1.StatementReply, error) { return walletv1.StatementReply{}, nil }
	o := r.step(1, func() { r.press(alice, "st:0") })
	has(t, o[0].Text, "هنوز تراکنشی ندارید")
	has(t, o[0].Markup, "m:topup")
	r.be.statement = func(int64, int64, int) (walletv1.StatementReply, error) {
		return walletv1.StatementReply{}, errorsv1.New(errorsv1.CodeInternal, "pq: SECRET connection string")
	}
	o = r.step(1, func() { r.press(alice, "st:0") })
	has(t, o[0].Text, "کد پیگیری")
	lacks(t, o[0].Text, "SECRET", "pq:")
}

// ── top-up ─────────────────────────────────────────────────────────────────

func topupFake(r *rig) {
	r.be.topup = func(u int64, a moneyv1.Positive) (creatorv1.Topup, error) {
		return creatorv1.Topup{ID: 9, User: "user:1001", Amount: creatorv1.Money{Asset: "TON", Minor: a.Minor()},
			Method: "crypto", Memo: "tp-0b1c2d3e-aaaa-4bbb-8ccc-123456789abc", State: "pending", CreatedAt: time.Now()}, nil
	}
}

func TestTopupFlowShowsAddressMemoAndWarning(t *testing.T) {
	r := newRig(t, Config{TopupAddress: testAddr})
	topupFake(r)
	r.step(1, func() { r.press(alice, "m:topup") })
	o := r.step(1, func() { r.text(alice, "٢٫٥") })
	has(t, o[0].Text, "2.5 TON")
	tok := tokenButton(t, o[0].Markup, "tp:ok:")
	o = r.step(1, func() { r.press(alice, tok) })
	has(t, o[0].Text, "<code>"+testAddr+"</code>", "<code>tp-0b1c2d3e-aaaa-4bbb-8ccc-123456789abc</code>", "<code>2.5</code>",
		"⚠️ بدون کامنت", "به حساب شما نمی‌نشیند")
	has(t, o[0].Markup, `"copy_text":{"text":"`+testAddr+`"}`, `"copy_text":{"text":"tp-0b1c2d3e-aaaa-4bbb-8ccc-123456789abc"}`, `"copy_text":{"text":"2.5"}`)
	if o[0].Edit {
		t.Error("the result must be a new message")
	}
	if r.be.topupCalls != 1 {
		t.Fatal(r.be.topupCalls)
	}
	// pressing the used confirm again does nothing more
	r.stale(alice, tok)
	if r.be.topupCalls != 1 {
		t.Errorf("confirm twice made %d requests", r.be.topupCalls)
	}
}

func TestTopupDeepLinkOpensFlow(t *testing.T) {
	r := newRig(t, Config{TopupAddress: testAddr})
	topupFake(r)
	o := r.step(1, func() { r.text(alice, "/start topup") })
	has(t, o[0].Text, "شارژ کیف پول")
	has(t, o[0].Markup, "tp:q:5")
	if o[0].Edit {
		t.Error("a deep link must send a new message")
	}
	// the flow is live: typing an amount continues it
	o = r.step(1, func() { r.text(alice, "1") })
	has(t, o[0].Text, "1 TON")
	// an unknown payload is just the menu
	o = r.step(1, func() { r.text(alice, "/start whatever") })
	has(t, o[0].Text, "کیف پول")
	has(t, o[0].Markup, "m:bal")
}

func TestTopupOffWithoutAddressAndBadAmounts(t *testing.T) {
	r := newRig(t, Config{})
	o := r.step(1, func() { r.press(alice, "m:topup") })
	has(t, o[0].Text, "فعلاً فعال نیست")
	r2 := newRig(t, Config{TopupAddress: testAddr})
	r2.step(1, func() { r2.press(alice, "m:topup") })
	for _, bad := range []string{"-1", "0", "abc", "1.0000000001"} {
		o := r2.step(1, func() { r2.text(alice, bad) })
		has(t, o[0].Text, "مبلغ را با عدد بنویسید")
	}
	if r2.be.topupCalls != 0 {
		t.Fatal("bad amount reached creator")
	}
}

func TestTopupListAndShow(t *testing.T) {
	r := newRig(t, Config{TopupAddress: testAddr})
	r.be.topups = func(u int64) (creatorv1.TopupList, error) {
		return creatorv1.TopupList{Items: []creatorv1.Topup{
			{ID: 1, Amount: creatorv1.Money{Asset: "TON", Minor: 1e9}, Memo: "tp-old", State: "approved", CreatedAt: time.Now().Add(-48 * time.Hour)},
			{ID: 2, Amount: creatorv1.Money{Asset: "TON", Minor: 2e9}, Memo: "tp-new", State: "pending", CreatedAt: time.Now()},
			{ID: 3, Amount: creatorv1.Money{Asset: "TON", Minor: 3e9}, Memo: "tp-rej", State: "rejected", Note: "<b>x</b>", CreatedAt: time.Now().Add(-time.Hour)},
		}}, nil
	}
	o := r.step(1, func() { r.press(alice, "tp:list") })
	has(t, o[0].Text, "واریز شد", "در انتظار واریز", "رد شد", "&lt;b&gt;x&lt;/b&gt;")
	if strings.Index(o[0].Text, "2 TON") > strings.Index(o[0].Text, "1 TON") {
		t.Error("newest first expected")
	}
	has(t, o[0].Markup, "tp:show:2")
	lacks(t, o[0].Markup, "tp:show:1")
	o = r.step(1, func() { r.press(alice, "tp:show:2") })
	has(t, o[0].Text, "tp-new", testAddr, "بدون کامنت")
	o = r.step(1, func() { r.press(alice, "tp:show:99") })
	has(t, o[0].Text, "پیدا نشد")
}

// ── transfer ───────────────────────────────────────────────────────────────

func p2pOK(r *rig) {
	r.be.p2p = func(key string, from, to int64, a moneyv1.Positive) (walletv1.P2PReply, error) {
		return walletv1.P2PReply{TransactionID: "tx1", DailyRemaining: ton(4e9)}, nil
	}
}

// startSend drives amount and recipient and returns the confirm output.
func startSend(t *testing.T, r *rig, amount string, to func()) out {
	t.Helper()
	r.step(1, func() { r.press(alice, "m:send") })
	o := r.step(1, func() { r.text(alice, amount) })
	has(t, o[0].Markup, "request_users", "انصراف")
	// recipient step answers with the removal message then the confirm
	o = r.step(2, to)
	if !strings.Contains(o[0].Markup, "remove_keyboard") {
		t.Errorf("reply keyboard not removed: %s", o[0].Markup)
	}
	return o[1]
}

func TestTransferByPickerSuccessNotifiesRecipient(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	c := startSend(t, r, "0.5", func() { r.picked(alice, bob, "باب") })
	has(t, c.Text, "0.5 TON", "باب", "<code>2002</code>", "برگشت ندارد", "باقیِ سقف امروز بعد از این: 3.5 TON")
	tok := tokenButton(t, c.Markup, "sd:ok:")
	o := r.step(2, func() { r.press(alice, tok) })
	has(t, o[0].Text, "انتقال انجام شد", "4 TON")
	if o[1].Chat != bob || !strings.Contains(o[1].Text, "0.5 TON") || !strings.Contains(o[1].Text, "1001") {
		t.Errorf("recipient notice: %+v", o[1])
	}
	calls := r.be.p2pCalls
	if len(calls) != 1 || calls[0].From != alice || calls[0].To != bob || calls[0].Minor != 5e8 || calls[0].Key == "" {
		t.Fatalf("%+v", calls)
	}
}

func TestTransferByTypedIDAndConfirmTwice(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	c := startSend(t, r, "1", func() { r.text(alice, "۲۰۰۲") })
	tok := tokenButton(t, c.Markup, "sd:ok:")
	r.step(2, func() { r.press(alice, tok) })
	r.stale(alice, tok)
	if len(r.be.p2pCalls) != 1 {
		t.Fatalf("confirm twice ran %d transfers", len(r.be.p2pCalls))
	}
}

func TestTransferConfirmByAnotherUserDoesNothing(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	c := startSend(t, r, "1", func() { r.text(alice, "2002") })
	tok := tokenButton(t, c.Markup, "sd:ok:")
	r.stale(bob, tok)
	if len(r.be.p2pCalls) != 0 {
		t.Fatal("another user's press moved money")
	}
	// the owner can still use it, and the sender is the owner
	r.step(2, func() { r.press(alice, tok) })
	if len(r.be.p2pCalls) != 1 || r.be.p2pCalls[0].From != alice {
		t.Fatalf("%+v", r.be.p2pCalls)
	}
}

func TestTransferNotifyFailureIsNotAFailure(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	r.tg.failTo[bob] = true
	c := startSend(t, r, "1", func() { r.text(alice, "2002") })
	tok := tokenButton(t, c.Markup, "sd:ok:")
	o := r.step(1, func() { r.press(alice, tok) })
	has(t, o[0].Text, "انتقال انجام شد")
	time.Sleep(60 * time.Millisecond)
	for _, x := range r.tg.outs() {
		if x.Chat == alice && strings.Contains(x.Text, "کد پیگیری") {
			t.Fatalf("notify failure surfaced: %s", x.Text)
		}
	}
}

func TestTransferExpiredFlow(t *testing.T) {
	r := newRig(t, Config{})
	// no flow: a typed amount is not a transfer
	o := r.step(1, func() { r.text(alice, "5") })
	has(t, o[0].Text, "کیف پول")
	// a token that never existed
	r.stale(alice, "sd:ok:doesnotexist")
	if len(r.be.p2pCalls) != 0 {
		t.Fatal("ran")
	}
}

func TestTransferSelfAndBadRecipient(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	r.step(1, func() { r.press(alice, "m:send") })
	r.step(1, func() { r.text(alice, "1") })
	o := r.step(1, func() { r.text(alice, "1001") })
	has(t, o[0].Text, "برای خودتان")
	o = r.step(1, func() { r.text(alice, "hello") })
	has(t, o[0].Text, "شناسهٔ عددی")
	o = r.step(2, func() { r.text(alice, "2002") })
	has(t, o[1].Text, "انتقال 1 TON", "گیرنده")
	// "لغو" abandons
	r.step(1, func() { r.press(alice, "m:send") })
	r.step(1, func() { r.text(alice, "1") })
	o = r.step(2, func() { r.text(alice, "لغو") })
	has(t, o[0].Text, "انصراف")
	if !strings.Contains(o[0].Markup, "remove_keyboard") {
		t.Error("keyboard left behind")
	}
}

func TestTransferRefusals(t *testing.T) {
	cases := map[string]string{
		walletv1.ReasonRecipientUnknown:  "هنوز کیف پول ندارد",
		walletv1.ReasonDailyCapExceeded:  "سقف انتقال روزانه",
		walletv1.ReasonP2POverLimit:      "سقف هر انتقال",
		walletv1.ReasonSelfTransfer:      "برای خودتان",
		walletv1.ReasonInsufficientFunds: "موجودی کافی نیست",
	}
	for reason, want := range cases {
		t.Run(reason, func(t *testing.T) {
			r := newRig(t, Config{})
			r.be.p2p = func(string, int64, int64, moneyv1.Positive) (walletv1.P2PReply, error) {
				return walletv1.P2PReply{}, refusal(errorsv1.CodeFailedPrecondition, reason)
			}
			c := startSend(t, r, "1", func() { r.text(alice, "2002") })
			o := r.step(1, func() { r.press(alice, tokenButton(t, c.Markup, "sd:ok:")) })
			has(t, o[0].Text, want, "کد پیگیری")
			lacks(t, o[0].Text, "internal detail")
			has(t, o[0].Markup, "m:home")
		})
	}
}

func TestTransferTimeoutThenRetryUsesSameKey(t *testing.T) {
	r := newRig(t, Config{})
	n := 0
	r.be.p2p = func(key string, from, to int64, a moneyv1.Positive) (walletv1.P2PReply, error) {
		n++
		if n == 1 {
			return walletv1.P2PReply{}, errorsv1.New(errorsv1.CodeDeadlineExceeded, "no reply")
		}
		return walletv1.P2PReply{DailyRemaining: ton(1e9), Replayed: true}, nil
	}
	c := startSend(t, r, "1", func() { r.text(alice, "2002") })
	o := r.step(1, func() { r.press(alice, tokenButton(t, c.Markup, "sd:ok:")) })
	has(t, o[0].Text, "نمی‌دانیم")
	tok2 := tokenButton(t, o[0].Markup, "sd:re:")
	o = r.step(1, func() { r.press(alice, tok2) })
	has(t, o[0].Text, "انتقال انجام شد")
	k := r.be.p2pCalls
	if len(k) != 2 || k[0].Key != k[1].Key {
		t.Fatalf("keys differ: %+v", k)
	}
	// the first try's answer was lost, so the recipient hears it now, once,
	// however often the button is pressed again
	r.press(alice, tok2)
	r.press(alice, tok2)
	toldOnce(t, r)
}

// toldOnce waits for the bot to settle and counts the recipient's notices.
func toldOnce(t *testing.T, r *rig) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	told := 0
	for _, x := range r.tg.outs() {
		if x.Chat == bob {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("recipient told %d times, want 1", told)
	}
}

func TestRecipientIsToldOnceWhenTheButtonIsPressedAgain(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	c := startSend(t, r, "1", func() { r.text(alice, "2002") })
	button := tokenButton(t, c.Markup, "sd:ok:")
	r.press(alice, button)
	r.press(alice, button)
	r.press(alice, button)
	toldOnce(t, r)
	if n := len(r.be.p2pCalls); n != 1 {
		t.Fatalf("%d transfers", n)
	}
}

// ── withdraw ───────────────────────────────────────────────────────────────

func wdOK(r *rig) {
	r.be.withdraw = func(key string, u int64, a moneyv1.Positive, addr, memo string) (walletv1.WithdrawReply, error) {
		return walletv1.WithdrawReply{Withdrawal: walletv1.Withdrawal{ID: 12, TelegramID: u, Status: walletv1.WithdrawPending,
			Amount: a.Amount(), Fee: ton(5e7), Payout: ton(a.Minor() - 5e7), Address: addr, Memo: memo, CreatedAt: time.Now()}}, nil
	}
}

func driveWithdraw(t *testing.T, r *rig, amount, addr string, memo string) out {
	t.Helper()
	o := r.step(1, func() { r.press(alice, "wd:new") })
	has(t, o[0].Text, "قابل برداشت")
	r.step(1, func() { r.text(alice, amount) })
	o = r.step(1, func() { r.text(alice, addr) })
	has(t, o[0].Text, "کامنت", "صرافی")
	if memo == "" {
		o = r.step(1, func() { r.press(alice, "wd:nomemo") })
	} else {
		o = r.step(1, func() { r.text(alice, memo) })
	}
	return o[0]
}

func TestWithdrawFlowEndToEnd(t *testing.T) {
	r := newRig(t, Config{})
	wdOK(r)
	c := driveWithdraw(t, r, "۲", testAddr, "12345")
	has(t, c.Text, "2 TON", "0.05 TON", "به آدرس می‌رسد", "1.95 TON", "<code>"+testAddr+"</code>", "<code>12345</code>", "دستی بررسی", "لغو کنید")
	has(t, c.Markup, `"copy_text":{"text":"`+testAddr+`"}`, `"copy_text":{"text":"12345"}`)
	o := r.step(1, func() { r.press(alice, tokenButton(t, c.Markup, "wd:ok:")) })
	has(t, o[0].Text, "برداشت 2 TON ثبت شد", "1.95 TON", "فوری نیست", "دستی", "🟡")
	lacks(t, o[0].Text, "12", "اپراتور")
	if o[0].Edit {
		t.Error("the result must be a new message")
	}
	has(t, o[0].Markup, "wc:ask:12")
	k := r.be.wdCalls
	if len(k) != 1 || k[0].User != alice || k[0].Minor != 2e9 || k[0].Addr != testAddr || k[0].Memo != "12345" || k[0].Key == "" {
		t.Fatalf("%+v", k)
	}
}

func TestWithdrawNoMemoAndConfirmTwiceAndOtherUser(t *testing.T) {
	r := newRig(t, Config{})
	wdOK(r)
	c := driveWithdraw(t, r, "3", testAddr, "")
	has(t, c.Text, "کامنت: ندارد", "0.05 TON")
	tok := tokenButton(t, c.Markup, "wd:ok:")
	r.stale(bob, tok)
	if len(r.be.wdCalls) != 0 {
		t.Fatal("other user's press ran")
	}
	r.step(1, func() { r.press(alice, tok) })
	r.stale(alice, tok)
	if len(r.be.wdCalls) != 1 || r.be.wdCalls[0].User != alice {
		t.Fatalf("%+v", r.be.wdCalls)
	}
}

func TestWithdrawInputValidation(t *testing.T) {
	r := newRig(t, Config{})
	r.step(1, func() { r.press(alice, "wd:new") })
	o := r.step(1, func() { r.text(alice, "0.5") })
	has(t, o[0].Text, "کمترین مبلغ برداشت", "1 TON")
	if len(r.be.wdCalls) != 0 {
		t.Fatal("below the minimum reached walletd")
	}
	r.step(1, func() { r.text(alice, "2") })
	o = r.step(1, func() { r.text(alice, "UQCD39VS5jcptHL8vMjEXrzGaRcCVYto7HUn4bpAOg8xqEBX") }) // bad checksum
	has(t, o[0].Text, "درست نیست")
	o = r.step(1, func() { r.text(alice, testAddr) })
	has(t, o[0].Text, "کامنت")
	o = r.step(1, func() { r.text(alice, "bad\x01memo") })
	has(t, o[0].Text, "پذیرفته نشد")
	o = r.step(1, func() { r.text(alice, strings.Repeat("a", 121)) })
	has(t, o[0].Text, "پذیرفته نشد")
	if len(r.be.wdCalls) != 0 {
		t.Fatal("invalid input reached walletd")
	}
}

func TestWithdrawRefusals(t *testing.T) {
	cases := map[string]string{
		walletv1.ReasonWithdrawBelowMin:     "کمترین مبلغ برداشت",
		walletv1.ReasonWithdrawPendingLimit: "یک درخواست برداشت باز",
		walletv1.ReasonInsufficientFunds:    "موجودی کافی نیست",
		walletv1.ReasonNotWithdrawable:      "فقط TON قابل برداشت",
		walletv1.ReasonBadAddress:           "آدرس TON درست نیست",
		walletv1.ReasonBadMemo:              "کامنت پذیرفته نشد",
	}
	for reason, want := range cases {
		t.Run(reason, func(t *testing.T) {
			r := newRig(t, Config{})
			r.be.withdraw = func(string, int64, moneyv1.Positive, string, string) (walletv1.WithdrawReply, error) {
				return walletv1.WithdrawReply{}, refusal(errorsv1.CodeFailedPrecondition, reason)
			}
			c := driveWithdraw(t, r, "2", testAddr, "")
			o := r.step(1, func() { r.press(alice, tokenButton(t, c.Markup, "wd:ok:")) })
			has(t, o[0].Text, want, "کد پیگیری")
		})
	}
}

func TestWithdrawTimeoutRetryKeepsKey(t *testing.T) {
	r := newRig(t, Config{})
	n := 0
	r.be.withdraw = func(key string, u int64, a moneyv1.Positive, addr, memo string) (walletv1.WithdrawReply, error) {
		n++
		if n == 1 {
			return walletv1.WithdrawReply{}, errorsv1.New(errorsv1.CodeUnavailable, "nobody")
		}
		return walletv1.WithdrawReply{Replayed: true, Withdrawal: walletv1.Withdrawal{ID: 3, Status: walletv1.WithdrawPending,
			Amount: a.Amount(), Fee: ton(5e7), Payout: ton(a.Minor() - 5e7)}}, nil
	}
	c := driveWithdraw(t, r, "2", testAddr, "")
	o := r.step(1, func() { r.press(alice, tokenButton(t, c.Markup, "wd:ok:")) })
	has(t, o[0].Text, "نمی‌دانیم")
	o = r.step(1, func() { r.press(alice, tokenButton(t, o[0].Markup, "wd:re:")) })
	has(t, o[0].Text, "ثبت شد")
	k := r.be.wdCalls
	if len(k) != 2 || k[0].Key != k[1].Key {
		t.Fatalf("%+v", k)
	}
}

func TestWithdrawalsListStatusesAndCancel(t *testing.T) {
	r := newRig(t, Config{})
	r.be.withdrawn = func(u int64, before int64, l int) (walletv1.WithdrawalList, error) {
		if u != alice {
			t.Errorf("list for %d", u)
		}
		mk := func(id int64, st string) walletv1.Withdrawal {
			return walletv1.Withdrawal{ID: id, Status: st, Amount: ton(2e9), Fee: ton(5e7), Payout: ton(1_950_000_000), Address: testAddr, CreatedAt: time.Now()}
		}
		w := []walletv1.Withdrawal{mk(5, "pending"), mk(4, "processing"), mk(3, "sent"), mk(2, "rejected"), mk(1, "cancelled")}
		w[2].TxHash = "abcdef0123"
		w[3].RejectReason = "آدرس <مشکوک>"
		return walletv1.WithdrawalList{Items: w, NextBefore: 1}, nil
	}
	o := r.step(1, func() { r.press(alice, "wl:0") })
	has(t, o[0].Text, "🟡 در انتظار بررسی", "🟡 در حال پرداخت", "<code>abcdef0123</code>", "دلیل: آدرس &lt;مشکوک&gt;", "⚪️ لغو شد", "🟢 ارسال شد", "🔴 رد شد", "صفحهٔ 1")
	has(t, o[0].Markup, `"copy_text":{"text":"abcdef0123"}`)
	lacks(t, o[0].Text, testAddr) // shortened in the list
	has(t, o[0].Markup, "wc:ask:5", "wl:1:2")
	lacks(t, o[0].Markup, "wc:ask:4", "wc:ask:3", "wc:ask:2", "wc:ask:1")

	r.be.cancel = func(key string, u, id int64) (walletv1.WithdrawReply, error) {
		if u != alice || id != 5 {
			t.Errorf("cancel %d %d", u, id)
		}
		return walletv1.WithdrawReply{}, nil
	}
	o = r.step(1, func() { r.press(alice, "wc:ask:5") })
	has(t, o[0].Text, "برمی‌گردد")
	tok := tokenButton(t, o[0].Markup, "wc:ok:")
	o = r.step(1, func() { r.press(alice, tok) })
	has(t, o[0].Text, "لغو شد", "برگشت")
	r.stale(alice, tok)
	if len(r.be.cancelKeys) != 1 {
		t.Fatalf("cancel ran %d times", len(r.be.cancelKeys))
	}
}

func TestCancelNotCancellable(t *testing.T) {
	r := newRig(t, Config{})
	r.be.cancel = func(string, int64, int64) (walletv1.WithdrawReply, error) {
		return walletv1.WithdrawReply{}, refusal(errorsv1.CodeFailedPrecondition, walletv1.ReasonNotCancellable)
	}
	o := r.step(1, func() { r.press(alice, "wc:ask:7") })
	o = r.step(1, func() { r.press(alice, tokenButton(t, o[0].Markup, "wc:ok:")) })
	has(t, o[0].Text, "پرداخت این برداشت شروع شده", "دیگر قابل لغو نیست")
}

func TestCancelOtherUserCannotUseToken(t *testing.T) {
	r := newRig(t, Config{})
	r.be.cancel = func(string, int64, int64) (walletv1.WithdrawReply, error) { return walletv1.WithdrawReply{}, nil }
	o := r.step(1, func() { r.press(alice, "wc:ask:7") })
	tok := tokenButton(t, o[0].Markup, "wc:ok:")
	r.stale(bob, tok)
	if len(r.be.cancelKeys) != 0 {
		t.Fatal("other user cancelled")
	}
}

func TestMenuClearsFlow(t *testing.T) {
	r := newRig(t, Config{TopupAddress: testAddr})
	topupFake(r)
	r.step(1, func() { r.press(alice, "m:topup") })
	r.step(1, func() { r.press(alice, "m:home") })
	o := r.step(1, func() { r.text(alice, "5") })
	has(t, o[0].Text, "کیف پول")
	lacks(t, o[0].Text, "گیرنده")
}

// no internal text from an error ever reaches the user, for every code
func TestNoInternalTextLeaks(t *testing.T) {
	for _, code := range []errorsv1.Code{errorsv1.CodeInternal, errorsv1.CodeUnavailable, errorsv1.CodeDeadlineExceeded,
		errorsv1.CodeUnauthenticated, errorsv1.CodePermissionDenied, errorsv1.CodeInvalidArgument, errorsv1.CodeConflict} {
		r := newRig(t, Config{})
		r.be.balance = func(int64) (walletv1.BalanceReply, error) {
			b, _ := json.Marshal(code)
			return walletv1.BalanceReply{}, errorsv1.New(code, "LEAK "+string(b))
		}
		o := r.step(1, func() { r.press(alice, "m:bal") })
		lacks(t, o[0].Text, "LEAK")
		has(t, o[0].Text, "کد پیگیری")
	}
}

// ── limits come from walletd ───────────────────────────────────────────────

func TestWithdrawStartShowsMinAndFeeFromWalletd(t *testing.T) {
	r := newRig(t, Config{})
	r.be.limits = func(int64) (walletv1.LimitsReply, error) {
		l := defaultLimits(0)
		l.WithdrawMin, l.WithdrawFee = ton(3e9), ton(2e8)
		return l, nil
	}
	o := r.step(1, func() { r.press(alice, "m:wd") })
	has(t, o[0].Text, "کمترین مبلغ: 3 TON", "کارمزد هر برداشت: 0.2 TON")
	o = r.step(1, func() { r.press(alice, "wd:new") })
	has(t, o[0].Text, "3 TON", "0.2 TON")
	// below the walletd minimum is refused in the bot; at the minimum is accepted
	o = r.step(1, func() { r.text(alice, "2.9") })
	has(t, o[0].Text, "کمترین مبلغ برداشت", "3 TON")
	o = r.step(1, func() { r.text(alice, "3") })
	has(t, o[0].Text, "آدرس TON")
	// the confirm screen uses the fee walletd reports now
	r.step(1, func() { r.text(alice, testAddr) })
	o = r.step(1, func() { r.press(alice, "wd:nomemo") })
	has(t, o[0].Text, "کارمزد: 0.2 TON", "به آدرس می‌رسد: <b>2.8 TON</b>")
}

func TestLimitsUnreadableInventsNothingAndConfirmStillWorks(t *testing.T) {
	r := newRig(t, Config{})
	r.be.limits = func(int64) (walletv1.LimitsReply, error) {
		return walletv1.LimitsReply{}, errorsv1.New(errorsv1.CodeUnavailable, "down")
	}
	wdOK(r)
	p2pOK(r)
	o := r.step(1, func() { r.press(alice, "m:wd") })
	has(t, o[0].Text, "نتوانستیم بخوانیم")
	lacks(t, o[0].Text, "کمترین مبلغ: ")
	// even a tiny amount is not refused by the bot: walletd is the authority
	r.step(1, func() { r.press(alice, "wd:new") })
	r.step(1, func() { r.text(alice, "0.01") })
	r.step(1, func() { r.text(alice, testAddr) })
	c := r.step(1, func() { r.press(alice, "wd:nomemo") })[0]
	has(t, c.Text, "نتوانستیم بخوانیم", "ثبت درخواست همچنان ممکن است")
	lacks(t, c.Text, "0.05", "به آدرس می‌رسد")
	r.step(1, func() { r.press(alice, tokenButton(t, c.Markup, "wd:ok:")) })
	if len(r.be.wdCalls) != 1 {
		t.Fatal("confirm did not work without limits")
	}
	// the transfer flow too
	o = r.step(1, func() { r.press(alice, "m:send") })
	has(t, o[0].Text, "سقف انتقال را الان نتوانستیم بخوانیم")
	r.step(1, func() { r.text(alice, "9") })
	o = r.step(2, func() { r.text(alice, "2002") })
	has(t, o[1].Text, "نتوانستیم بخوانیم")
	r.step(2, func() { r.press(alice, tokenButton(t, o[1].Markup, "sd:ok:")) })
	if len(r.be.p2pCalls) != 1 {
		t.Fatal("transfer confirm did not work without limits")
	}
}

func TestTransferShowsMaxAndRemainingAndRefusesOverThem(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	o := r.step(1, func() { r.press(alice, "m:send") })
	has(t, o[0].Text, "حداکثر هر انتقال: 2 TON", "باقی‌ماندهٔ سقف امروز: 4 TON")
	if got := r.be.limitCalls; len(got) == 0 || got[len(got)-1] != alice {
		t.Fatalf("remaining must be asked for the authenticated user: %v", got)
	}
	o = r.step(1, func() { r.text(alice, "2.5") })
	has(t, o[0].Text, "حداکثر هر انتقال", "2 TON")
	// remaining 1 TON left today
	r.be.limits = func(u int64) (walletv1.LimitsReply, error) {
		l := defaultLimits(u)
		left := ton(1e9)
		l.P2PDailyRemaining = &left
		return l, nil
	}
	o = r.step(1, func() { r.text(alice, "1.5") })
	has(t, o[0].Text, "از سقف امروز شما فقط", "1 TON")
	r.step(1, func() { r.text(alice, "1") })
	o = r.step(2, func() { r.text(alice, "2002") })
	has(t, o[1].Text, "حداکثر هر انتقال: 2 TON", "باقیِ سقف امروز بعد از این: 0 TON")
	if len(r.be.p2pCalls) != 0 {
		t.Fatal("refused amounts reached walletd")
	}
}

// Every user-facing string follows the guide: the owner's terms («کامنت», never
// memo), no Latin word except TON, no Persian digit, and every
// screen starts with an icon.
func TestNoLatinWordsOrMemoInAnyScreen(t *testing.T) {
	r := newRig(t, Config{TopupAddress: testAddr, CreatorURL: "https://t.me/creatorbot", AdsURL: "https://t.me/adsbot"})
	driveEverything(t, r)
	for _, reason := range ErrTable() {
		checkText(t, reason)
	}
	for _, o := range r.tg.outs() {
		checkText(t, o.Text)
		if strings.Contains(strings.ToLower(o.Text), "memo") {
			t.Errorf("memo in:\n%s", o.Text)
		}
		for _, b := range parseButtons(t, o.Markup) {
			// a copy button's value is Latin by design; its label is not
			if w := latinWord.FindString(tonWord.ReplaceAllString(b.Text, " ")); w != "" {
				t.Errorf("Latin word %q in button %q", w, b.Text)
			}
			if persianDigit.MatchString(b.Text) {
				t.Errorf("Persian digit in button %q", b.Text)
			}
			if len(b.Data) > 64 {
				t.Errorf("callback_data over 64 bytes: %q", b.Data)
			}
		}
	}
}

// checkText fails on Latin words outside <code> and Persian digits, and on a
// screen whose first character is not an icon.
func checkText(t *testing.T, text string) {
	t.Helper()
	plain := stripMarkup(text)
	if m := latinWord.FindString(plain); m != "" {
		t.Errorf("Latin word %q in:\n%s", m, text)
	}
	if m := persianDigit.FindString(text); m != "" {
		t.Errorf("Persian digit %q in:\n%s", m, text)
	}
	lead := strings.TrimPrefix(text, "<b>")
	if r, _ := utf8.DecodeRuneInString(lead); r == utf8.RuneError || unicode.IsLetter(r) || unicode.IsDigit(r) || r == '<' {
		t.Errorf("screen does not start with an icon:\n%s", text)
	}
}

var (
	latinWord    = regexp.MustCompile(`\b[A-Za-z]{2,}\b`)
	persianDigit = regexp.MustCompile(`[۰-۹٠-٩]`)
	codeSpan     = regexp.MustCompile(`(?s)<code>.*?</code>`)
	tagSpan      = regexp.MustCompile(`<[^>]*>`)
	tonWord      = regexp.MustCompile(`\bTON\b`)
)

// stripMarkup drops code spans (addresses, ids, copy values), tags and the word TON.
func stripMarkup(s string) string {
	s = codeSpan.ReplaceAllString(s, " ")
	s = tagSpan.ReplaceAllString(s, " ")
	return tonWord.ReplaceAllString(s, " ")
}

type button struct {
	Text  string `json:"text"`
	Style string `json:"style"`
	Data  string `json:"callback_data"`
	URL   string `json:"url"`
	Copy  *struct {
		Text string `json:"text"`
	} `json:"copy_text"`
	Pick *struct{} `json:"request_users"`
}

// parseButtonRows reads inline or reply keyboard markup, row by row.
func parseButtonRows(t *testing.T, markup string) [][]button {
	t.Helper()
	var m struct {
		Inline [][]button `json:"inline_keyboard"`
		Reply  [][]button `json:"keyboard"`
	}
	if markup == "" || markup == "null" {
		return nil
	}
	if err := json.Unmarshal([]byte(markup), &m); err != nil {
		t.Fatalf("markup %q: %v", markup, err)
	}
	if m.Inline != nil {
		return m.Inline
	}
	return m.Reply
}

func parseButtons(t *testing.T, markup string) []button {
	var all []button
	for _, row := range parseButtonRows(t, markup) {
		all = append(all, row...)
	}
	return all
}
