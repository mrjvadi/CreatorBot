package botui

import (
	"slices"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

const recipientName = "مریم رضایی"

// walkData fills the fake wallet with what an ordinary person would have.
func walkData(r *rig) {
	topupFake(r)
	p2pOK(r)
	wdOK(r)
	at := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	r.be.statement = func(_, before int64, _ int) (walletv1.StatementReply, error) {
		if before == 0 {
			return walletv1.StatementReply{NextBefore: 5, Entries: []walletv1.StatementEntry{
				{Reason: "p2p", Amount: ton(5e8), Counterparty: "user:52718364:TON", At: at},
				{Reason: "topup", Amount: ton(3e9), At: at.Add(-30 * time.Hour)},
				{Reason: "withdraw.hold", Amount: ton(-2e9), At: at.Add(-72 * time.Hour)},
				{Reason: "purchase", Amount: moneyv1.MustNew("CREDIT", -1e9), At: at.Add(-100 * time.Hour)},
				{Reason: "x.y", Amount: ton(-2e8), At: at.Add(-1000 * time.Hour)},
			}}, nil
		}
		return walletv1.StatementReply{Entries: []walletv1.StatementEntry{{Reason: "topup", Amount: ton(1e9), At: at}}}, nil
	}
	r.be.withdrawn = func(_, before int64, limit int) (walletv1.WithdrawalList, error) {
		mk := func(id int64, st string, minor int64) walletv1.Withdrawal {
			return walletv1.Withdrawal{ID: id, Status: st, Amount: ton(minor), Fee: ton(5e7), Payout: ton(minor - 5e7), Address: testAddr, CreatedAt: at.Add(-time.Duration(5-id) * 24 * time.Hour)}
		}
		w := []walletv1.Withdrawal{mk(5, "pending", 2e9), mk(4, "processing", 3e9), mk(3, "sent", 15e8), mk(2, "rejected", 4e9), mk(1, "cancelled", 1e9)}
		w[2].TxHash = "0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9"
		w[3].RejectReason = "آدرس مقصد با حساب شما نمی‌خواند"
		if limit == 1 {
			return walletv1.WithdrawalList{Items: w[:1]}, nil
		}
		return walletv1.WithdrawalList{Items: w, NextBefore: 1}, nil
	}
	r.be.topups = func(int64) (creatorv1.TopupList, error) {
		return creatorv1.TopupList{Items: []creatorv1.Topup{
			{ID: 1, Amount: creatorv1.Money{Asset: "TON", Minor: 1e9}, Memo: "tp-7f3a9c21", State: "pending", CreatedAt: at},
			{ID: 2, Amount: creatorv1.Money{Asset: "TON", Minor: 2e9}, Memo: "tp-1b44d0e8", State: "approved", CreatedAt: at.Add(-48 * time.Hour)},
		}}, nil
	}
	r.be.cancel = func(string, int64, int64) (walletv1.WithdrawReply, error) { return walletv1.WithdrawReply{}, nil }
}

// press names the screen a button leads to and presses it.
func (r *rig) open(name, data string) []out {
	r.name(name)
	return r.step(1, func() { r.press(alice, data) })
}

func (r *rig) say(name, text string) out {
	r.name(name)
	return r.step(1, func() { r.text(alice, text) })[0]
}

// driveEverything walks every screen of the bot once, so a test (or the review
// file) can look at all of them.
func driveEverything(t *testing.T, r *rig) {
	t.Helper()
	walkData(r)
	walkPages(r)
	walkTopup(t, r)
	walkWithdraw(t, r)
	walkTransfer(t, r)
	walkRefusals(t, r)
	walkEdges(t, r)
}

func walkPages(r *rig) {
	r.say("اولین شروع و منوی اصلی", "/start")
	r.say("راهنما", "/help")
	for _, p := range [][2]string{
		{"منوی اصلی", "m:home"}, {"موجودی", "m:bal"}, {"صورت‌حساب", "st:0"}, {"صورت‌حساب، صفحهٔ دوم", "st:5:2"},
		{"شروع شارژ", "m:topup"}, {"فهرست شارژهای من", "tp:list"}, {"جزئیات واریزِ در انتظار", "tp:show:1"},
		{"شارژِ بسته‌شده", "tp:show:2"}, {"برداشت", "m:wd"}, {"برداشت‌های من", "wl:0"}, {"تأیید لغو برداشت", "wc:ask:5"},
	} {
		r.open(p[0], p[1])
	}
}

func walkTopup(t *testing.T, r *rig) {
	r.open("شروع شارژ", "m:topup")
	r.say("مبلغ نادرست", "x")
	c := r.say("تأیید درخواست شارژ", "5")
	r.open("صفحهٔ واریز", tokenButton(t, c.Markup, "tp:ok:"))
}

func walkWithdraw(t *testing.T, r *rig) {
	r.open("مبلغ برداشت", "wd:new")
	r.say("مبلغ نادرست در برداشت", "x")
	r.say("کمتر از کمترین برداشت", "0.5")
	r.say("آدرس مقصد", "2")
	r.say("آدرس نادرست", "not an address")
	r.say("کامنت مقصد", testAddr)
	r.say("کامنت نادرست", "bad\x01")
	c := r.say("تأیید برداشت", "12345")
	r.open("برداشت ثبت شد", tokenButton(t, c.Markup, "wd:ok:"))
	o := r.open("تأیید لغو برداشت", "wc:ask:5")
	r.open("برداشت لغو شد", tokenButton(t, o[0].Markup, "wc:ok:"))
}

func walkTransfer(t *testing.T, r *rig) {
	r.open("مبلغ انتقال", "m:send")
	r.say("مبلغ نادرست در انتقال", "x")
	r.say("بیشتر از سقف هر انتقال", "9")
	r.say("انتخاب گیرنده", "1")
	r.say("گیرندهٔ نادرست", "hello")
	r.say("انتقال به خود", "1001")
	r.name("گیرنده انتخاب شد، تأیید انتقال")
	o := r.step(2, func() { r.picked(alice, bob, recipientName) })
	r.name("انتقال انجام شد")
	r.step(2, func() { r.press(alice, tokenButton(t, o[1].Markup, "sd:ok:")) })
	r.open("مبلغ انتقال", "m:send")
	r.say("انتخاب گیرنده", "1")
	r.name("انصراف در میانهٔ کار")
	r.step(2, func() { r.text(alice, "لغو") })
	r.step(2, func() { r.text(alice, "/cancel") })
}

var refusalNames = map[string]string{
	walletv1.ReasonKeyReused:            "دکمهٔ استفاده‌شده",
	walletv1.ReasonNotCancellable:       "دیگر قابل لغو نیست",
	walletv1.ReasonInsufficientFunds:    "موجودی ناکافی",
	walletv1.ReasonRecipientUnknown:     "گیرنده کیف پول ندارد",
	walletv1.ReasonSelfTransfer:         "انتقال به خود",
	walletv1.ReasonDailyCapExceeded:     "بیشتر از سقف روزانه",
	walletv1.ReasonP2POverLimit:         "بیشتر از سقف هر انتقال",
	walletv1.ReasonUnsupportedAsset:     "دارایی غیرقابل انتقال",
	walletv1.ReasonNotWithdrawable:      "دارایی غیرقابل برداشت",
	walletv1.ReasonWithdrawBelowMin:     "کمتر از کمترین برداشت",
	walletv1.ReasonBadAddress:           "آدرس نادرست",
	walletv1.ReasonBadMemo:              "کامنت پذیرفته‌نشده",
	walletv1.ReasonWithdrawPendingLimit: "یک برداشت باز دارید",
	walletv1.ReasonAssetDisabled:        "دارایی غیرفعال",
	walletv1.ReasonServiceNotAllowed:    "کار در دسترس نیست",
}

// walkRefusals is every refusal of a confirmed transfer, then a button from an
// older message.
func walkRefusals(t *testing.T, r *rig) {
	reasons := []string{walletv1.ReasonKeyReused, walletv1.ReasonNotCancellable}
	for reason := range refusals() {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	for _, reason := range reasons {
		r.be.p2p = func(string, int64, int64, moneyv1.Positive) (walletv1.P2PReply, error) {
			return walletv1.P2PReply{}, refusal(errorsv1.CodeFailedPrecondition, reason)
		}
		r.name("مبلغ انتقال")
		r.step(1, func() { r.press(alice, "m:send") })
		r.say("انتخاب گیرنده", "1")
		r.name("تأیید انتقال")
		o := r.step(2, func() { r.text(alice, "2002") })
		r.open("رد انتقال: "+refusalNames[reason], tokenButton(t, o[1].Markup, "sd:ok:"))
	}
	r.open("دکمهٔ قدیمی", "legacy:button")
}

// walkEdges is what a person sees when something is missing or unreadable.
func walkEdges(t *testing.T, r *rig) {
	down := errorsv1.New(errorsv1.CodeUnavailable, "down")
	r.be.p2p = func(string, int64, int64, moneyv1.Positive) (walletv1.P2PReply, error) {
		return walletv1.P2PReply{}, down
	}
	r.open("مبلغ انتقال", "m:send")
	r.say("انتخاب گیرنده", "1")
	r.name("تأیید انتقال")
	o := r.step(2, func() { r.text(alice, "2002") })
	r.open("جواب انتقال نرسید", tokenButton(t, o[1].Markup, "sd:ok:"))
	r.be.p2p = func(string, int64, int64, moneyv1.Positive) (walletv1.P2PReply, error) {
		return walletv1.P2PReply{}, errorsv1.New(errorsv1.CodeInternal, "boom")
	}
	r.open("مبلغ انتقال", "m:send")
	r.say("انتخاب گیرنده", "1")
	r.name("تأیید انتقال")
	o = r.step(2, func() { r.text(alice, "2002") })
	r.open("خطای داخلی هنگام انتقال", tokenButton(t, o[1].Markup, "sd:ok:"))
	r.be.topup = func(int64, moneyv1.Positive) (creatorv1.Topup, error) { return creatorv1.Topup{}, down }
	r.open("شروع شارژ", "m:topup")
	c := r.say("تأیید درخواست شارژ", "1")
	r.open("جواب درخواست شارژ نرسید", tokenButton(t, c.Markup, "tp:ok:"))
	walkEmpty(r, down)
}

func walkEmpty(r *rig, down error) {
	r.be.statement = func(int64, int64, int) (walletv1.StatementReply, error) { return walletv1.StatementReply{}, nil }
	r.be.withdrawn = nil
	r.be.topups = func(int64) (creatorv1.TopupList, error) { return creatorv1.TopupList{}, nil }
	r.open("صورت‌حساب خالی", "st:0")
	r.open("برداشت‌های خالی", "wl:0")
	r.open("شارژهای خالی", "tp:list")
	r.open("شارژِ ناپیدا", "tp:show:99")
	r.be.limits = func(int64) (walletv1.LimitsReply, error) { return walletv1.LimitsReply{}, down }
	r.open("برداشت وقتی کارمزد خوانده نشد", "m:wd")
	r.open("انتقال وقتی سقف خوانده نشد", "m:send")
	r.be.balance = func(int64) (walletv1.BalanceReply, error) { return walletv1.BalanceReply{}, down }
	r.open("منو بدون موجودی", "m:home")
	r.open("موجودی خوانده نشد", "m:bal")
}
