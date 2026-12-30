package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
)

var (
	memoRe = regexp.MustCompile(`TP-[0-9A-HJKMNP-TV-Z]{8}`)
	addrRe = regexp.MustCompile(`<code>([A-Za-z0-9_-]{48})</code>`)
)

// chainDeposit puts a transfer on the fake chain.
func (r *runner) chainDeposit(minor int64, memo string) error {
	body, _ := json.Marshal(map[string]any{"value": fmt.Sprint(minor), "comment": memo})
	resp, err := http.Post(r.faketon+"/_admin/transfer", "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("faketon: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("faketon: HTTP %d: %s", resp.StatusCode, raw)
	}
	return nil
}

// chainPayout is the operator's TON leaving the deposit address on the fake
// chain, as the design assumes (wallet/WITHDRAW.md 5: the operator pays from
// the deposit address). Without it the reconciler would see a surplus that no
// real stack would have.
func (r *runner) chainPayout(minor int64) error {
	raw, err := rawAddress(r.deposit)
	if err != nil {
		return err
	}
	resp, err := http.Get(r.faketon + "/api/v3/addressInformation?address=" + raw)
	if err != nil {
		return err
	}
	var info struct{ Balance string }
	err = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if err != nil {
		return err
	}
	var cur int64
	fmt.Sscan(info.Balance, &cur)
	if cur < minor {
		return fmt.Errorf("the fake chain holds %d, cannot pay out %d (is the deposit address the one faketon serves?)", cur, minor)
	}
	body, _ := json.Marshal(map[string]any{"balance": fmt.Sprint(cur - minor)})
	resp, err = http.Post(r.faketon+"/_admin/balance", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("faketon balance: HTTP %d", resp.StatusCode)
	}
	return nil
}

// rawAddress turns a user-friendly TON address into "0:<hex>", the form
// faketon keys its account by.
func rawAddress(friendly string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(friendly, "="))
	if err != nil || len(b) != 36 {
		return "", fmt.Errorf("deposit address %q is not a 36-byte friendly address", friendly)
	}
	return fmt.Sprintf("%d:%s", int8(b[1]), hex.EncodeToString(b[2:34])), nil
}

func (r *runner) walletHome(u int64) error {
	_, err := r.tg.sayAnd(walletBot, u, "/start", has("یکی را انتخاب کنید"))
	return err
}

// toHome leaves whatever screen the user is on through its way back to the
// menu: «منوی اصلی», or «انصراف» in the middle of a flow.
func (r *runner) toHome(bot string, u int64, marker string) error {
	h, err := r.tg.history(bot, u)
	if err != nil {
		return err
	}
	label := "منوی اصلی"
	if m, ok := lastBot(h); ok {
		if _, found := m.hasButton("منوی اصلی"); !found {
			label = "انصراف"
			if _, found := m.hasButton("انصراف"); !found {
				// a notice or a screen with no way back: a person types /start
				_, err = r.tg.sayAnd(bot, u, "/start", has(marker))
				return err
			}
		}
	}
	_, err = r.tg.pressAnd(bot, u, label, has(marker))
	return err
}

// walletSend runs the transfer flow up to the confirm screen.
func (r *runner) walletSendToConfirm(u int64, amount string, to int64) ([]msg, error) {
	t := r.tg
	if _, err := t.pressAnd(walletBot, u, "انتقال به کاربر", has("مبلغ TON را بنویسید")); err != nil {
		return nil, err
	}
	if _, err := t.sayAnd(walletBot, u, amount, has("انتخاب گیرنده")); err != nil {
		return nil, err
	}
	return t.act(walletBot, u, "share the recipient", func() error { return t.share(walletBot, u, 1, to) }, has("تأیید انتقال"))
}

func (r *runner) walletScenarios(ctx context.Context) error {
	const sc = "wallet"
	a, b, n := r.uid(1), r.uid(2), r.uid(3) // n never gets a wallet
	t := r.tg
	var topupID string

	if err := r.check(sc, "empty balance: bot and ledger agree", func() error {
		if err := r.walletHome(a); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "موجودی", has("موجودی TON: " + fa.Amount(0, 9, "TON"))); err != nil {
			return err
		}
		if got := r.bal(ctx, a); got != 0 {
			return fmt.Errorf("ledger balance %s", ton(got))
		}
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "top-up: address and TP- memo, deposit lands, balance rises, user gets the notice once", func() error {
		if _, err := t.pressAnd(walletBot, a, "شارژ", has("مبلغ شارژ را به TON")); err != nil {
			return err
		}
		if _, err := t.sayAnd(walletBot, a, "2", has("تأیید درخواست شارژ", fa.Amount(2*oneTON, 9, "TON"))); err != nil {
			return err
		}
		h, err := t.pressAnd(walletBot, a, "ثبت درخواست", has("درخواست شارژ ثبت شد"))
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		memo := memoRe.FindString(m.Text)
		addr := addrRe.FindStringSubmatch(m.Text)
		if memo == "" || addr == nil {
			return fmt.Errorf("no memo/address in the reply: %s", m.Plain())
		}
		if addr[1] != r.deposit {
			return fmt.Errorf("bot shows address %s, creator watches %s", addr[1], r.deposit)
		}
		topupID = memo
		before := r.chain(ctx)
		if err := r.chainDeposit(2*oneTON, memo); err != nil {
			return err
		}
		if err := r.wantBal(ctx, a, 2*oneTON); err != nil {
			return err
		}
		if got := r.chain(ctx); got-before != -2*oneTON {
			return fmt.Errorf("chain:ton moved by %d, want -2 TON", got-before)
		}
		// The notice comes from walletbot's token (TOPUP_NOTICE_BOT_TOKEN), carries
		// the amount and a button that opens walletbot; creatorbot sends none.
		h, err = t.await(walletBot, a, "the top-up notice", anyHas("شارژ کیف پول واریز شد", fa.Amount(2*oneTON, 9, "TON")))
		if err != nil {
			return err
		}
		n0, _ := lastBot(h)
		if bt, ok := n0.hasButton("باز کردن کیف پول"); !ok || bt.URL != "https://t.me/"+walletBot {
			return fmt.Errorf("notice button: %+v", n0.Keyboard)
		}
		time.Sleep(7 * time.Second) // several sweeps: still exactly one
		h, _ = t.history(walletBot, a)
		if c := count(h, "شارژ کیف پول واریز شد"); c != 1 {
			return fmt.Errorf("%d top-up notices from walletbot, want exactly 1", c)
		}
		if hc, _ := t.history(creatorBot, a); count(hc, "شارژ کیف پول واریز شد") != 0 {
			return fmt.Errorf("creatorbot sent a top-up notice")
		}
		if _, err := t.pressAnd(walletBot, a, "موجودی", has("موجودی TON: " + fa.Amount(2*oneTON, 9, "TON"))); err != nil {
			// the wallet screen may be stale; ask again from the menu
			if err2 := r.walletHome(a); err2 != nil {
				return err
			}
			if _, err := t.pressAnd(walletBot, a, "موجودی", has("موجودی TON: " + fa.Amount(2*oneTON, 9, "TON"))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	_ = topupID

	if err := r.fund(ctx, b, 1*oneTON); err != nil { // b has a wallet; a second funding for the recipient
		return fmt.Errorf("fund recipient: %w", err)
	}
	if err := r.fund(ctx, a, 6*oneTON); err != nil {
		return fmt.Errorf("fund sender: %w", err)
	}
	balA, balB := r.bal(ctx, a), r.bal(ctx, b)

	if err := r.check(sc, "transfer to a user with no wallet is refused recipient_unknown, nothing moves", func() error {
		if err := r.walletHome(a); err != nil {
			return err
		}
		h, err := r.walletSendToConfirm(a, "0.5", n)
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		if _, ok := m.hasButton("بله، انتقال بده"); !ok {
			return fmt.Errorf("no confirm button")
		}
		if _, err := t.pressAnd(walletBot, a, "بله، انتقال بده", has("هنوز کیف پول ندارد")); err != nil {
			return err
		}
		if r.bal(ctx, a) != balA {
			return fmt.Errorf("money moved")
		}
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "valid transfer moves the money; recipient is notified", func() error {
		if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
			return err
		}
		if _, err := r.walletSendToConfirm(a, "0.5", b); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "بله، انتقال بده", has("انتقال")); err != nil {
			return err
		}
		if err := r.wantBal(ctx, a, balA-oneTON/2); err != nil {
			return err
		}
		if err := r.wantBal(ctx, b, balB+oneTON/2); err != nil {
			return err
		}
		h, err := t.await(walletBot, b, "the recipient's notice", anyHas(fa.Amount(oneTON/2, 9, "TON")))
		if err != nil {
			return err
		}
		_ = h
		balA, balB = balA-oneTON/2, balB+oneTON/2
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "Confirm twice moves once; another user's press does nothing", func() error {
		if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
			return err
		}
		h, err := r.walletSendToConfirm(a, "1", b)
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		bt, ok := m.hasButton("بله، انتقال بده")
		if !ok {
			return fmt.Errorf("no confirm button")
		}
		// Someone else presses first (in a's chat): nothing may happen.
		if err := t.pressRaw(walletBot, b, a, m.ID, bt.Data, true); err != nil {
			return err
		}
		time.Sleep(2 * time.Second)
		if r.bal(ctx, a) != balA {
			return fmt.Errorf("another user's press moved money")
		}
		// a double-click: two callbacks for the same button, back to back.
		if err := t.pressRaw(walletBot, a, 0, m.ID, bt.Data, true); err != nil {
			return err
		}
		if err := t.pressRaw(walletBot, a, 0, m.ID, bt.Data, true); err != nil {
			return err
		}
		if err := r.wantBal(ctx, a, balA-oneTON); err != nil {
			return err
		}
		time.Sleep(3 * time.Second)
		if got := r.bal(ctx, a); got != balA-oneTON {
			return fmt.Errorf("after the double confirm sender has %s, want %s", ton(got), ton(balA-oneTON))
		}
		if got := r.bal(ctx, b); got != balB+oneTON {
			return fmt.Errorf("recipient has %s, want %s", ton(got), ton(balB+oneTON))
		}
		balA, balB = balA-oneTON, balB+oneTON
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "over the per-transfer max is refused; over the daily cap is refused", func() error {
		if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "انتقال به کاربر", has("مبلغ TON را بنویسید")); err != nil {
			return err
		}
		if _, err := t.sayAnd(walletBot, a, "2.5", has("حداکثر هر انتقال", fa.Amount(2*oneTON, 9, "TON"))); err != nil {
			return err
		}
		// Spend the rest of today's 5 TON cap: 0.5+1 so far, then 2 and 1.
		for _, amt := range []string{"2", "1"} {
			if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
				return err
			}
			if _, err := r.walletSendToConfirm(a, amt, b); err != nil {
				return err
			}
			if _, err := t.pressAnd(walletBot, a, "بله، انتقال بده", has("انتقال")); err != nil {
				return err
			}
			var d int64 = 2 * oneTON
			if amt == "1" {
				d = oneTON
			}
			if err := r.wantBal(ctx, a, balA-d); err != nil {
				return err
			}
			balA, balB = balA-d, balB+d
		}
		// 4.5 of 5 used: 0.6 does not fit.
		if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "انتقال به کاربر", has("مبلغ TON را بنویسید")); err != nil {
			return err
		}
		h, err := t.sayAnd(walletBot, a, "0.6", func(h []msg) bool {
			m, ok := lastBot(h)
			return ok && (strings.Contains(m.Plain(), "سقف") || strings.Contains(m.Plain(), "انتخاب گیرنده"))
		})
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		if strings.Contains(m.Plain(), "انتخاب گیرنده") { // the bot lets it through; the wallet must refuse
			if err := t.share(walletBot, a, 1, b); err != nil {
				return err
			}
			if _, err := t.await(walletBot, a, "confirm screen", has("تأیید انتقال")); err != nil {
				return err
			}
			if _, err := t.pressAnd(walletBot, a, "بله، انتقال بده", has("سقف انتقال روزانه")); err != nil {
				return err
			}
		}
		time.Sleep(time.Second)
		if r.bal(ctx, a) != balA {
			return fmt.Errorf("the capped transfer moved money")
		}
		return nil
	}); err != nil {
		return err
	}

	return r.withdrawScenarios(ctx, a, &balA)
}

func (r *runner) withdrawScenarios(ctx context.Context, a int64, balA *int64) error {
	const sc = "wallet"
	t := r.tg
	ledgerHeld := func() (int64, error) { return 0, nil }
	_ = ledgerHeld

	startWD := func(amount, addr string) error {
		if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "برداشت", has("کمترین مبلغ")); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "ثبت برداشت", has("مبلغ TON را بنویسید")); err != nil {
			return err
		}
		return nil
	}
	finishWD := func(amount, addr string) ([]msg, error) {
		if _, err := t.sayAnd(walletBot, a, amount, has("آدرس TON مقصد")); err != nil {
			return nil, err
		}
		if _, err := t.sayAnd(walletBot, a, addr, has("کامنت")); err != nil {
			return nil, err
		}
		if _, err := t.pressAnd(walletBot, a, "بدون کامنت", has("تأیید برداشت")); err != nil {
			return nil, err
		}
		return t.pressAnd(walletBot, a, "بله، ثبت برداشت", has("درخواست برداشت ثبت شد"))
	}
	latest := func() (walletv1.Withdrawal, error) {
		ws, err := r.withdrawals(ctx, a)
		if err != nil || len(ws) == 0 {
			return walletv1.Withdrawal{}, fmt.Errorf("no withdrawals (%v)", err)
		}
		return ws[0], nil
	}
	addr := r.deposit

	if err := r.check(sc, "withdraw: below the minimum and a bad address are refused", func() error {
		if err := startWD("", ""); err != nil {
			return err
		}
		if _, err := t.sayAnd(walletBot, a, "0.5", has("کمترین مبلغ")); err != nil {
			return err
		}
		if _, err := t.sayAnd(walletBot, a, "1.5", has("آدرس TON مقصد")); err != nil {
			return err
		}
		if _, err := t.sayAnd(walletBot, a, "not-an-address", has("آدرس TON معتبر نیست")); err != nil {
			return err
		}
		if ws, _ := r.withdrawals(ctx, a); len(ws) != 0 || r.bal(ctx, a) != *balA {
			return fmt.Errorf("a refused request left a trace")
		}
		return nil
	}); err != nil {
		return err
	}

	var w1 walletv1.Withdrawal
	if err := r.check(sc, "withdraw: a valid request holds the money; cancel returns it", func() error {
		if err := startWD("", ""); err != nil {
			return err
		}
		if _, err := finishWD("1.5", addr); err != nil {
			return err
		}
		var err error
		if w1, err = latest(); err != nil {
			return err
		}
		if w1.Status != walletv1.WithdrawPending || w1.Amount.Minor() != oneTON*3/2 {
			return fmt.Errorf("withdrawal %+v", w1)
		}
		if err := r.wantBal(ctx, a, *balA-oneTON*3/2); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "لغو این درخواست", has("لغو")); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "بله", has("لغو شد")); err != nil {
			return err
		}
		if err := r.wantBal(ctx, a, *balA); err != nil {
			return err
		}
		if w, _ := latest(); w.Status != walletv1.WithdrawCancelled {
			return fmt.Errorf("status %s", w.Status)
		}
		return nil
	}); err != nil {
		return err
	}

	var w2 walletv1.Withdrawal
	if err := r.check(sc, "withdraw: operator claims, user cancel refused not_cancellable, operator approves with a hash, ledger posts, user told", func() error {
		if err := startWD("", ""); err != nil {
			return err
		}
		if _, err := finishWD("1.5", addr); err != nil {
			return err
		}
		var err error
		if w2, err = latest(); err != nil {
			return err
		}
		// keep the cancel button of this very screen: the user presses it after the claim
		h, _ := t.history(walletBot, a)
		cm, _ := lastBot(h)
		cbtn, ok := cm.hasButton("لغو این درخواست")
		if !ok {
			return fmt.Errorf("no cancel button")
		}
		var claimed walletv1.Withdrawal
		if err := r.panel.do("POST", fmt.Sprintf("/api/admin/withdrawals/%d/claim", w2.ID), map[string]any{}, &claimed); err != nil {
			return fmt.Errorf("operator claim: %w", err)
		}
		if w, _ := latest(); w.Status != walletv1.WithdrawProcessing {
			return fmt.Errorf("after the claim status is %s", w.Status)
		}
		// the user tries to cancel: first the ask, then the confirm
		_, err = t.act(walletBot, a, "cancel after the claim", func() error { return t.pressRaw(walletBot, a, 0, cm.ID, cbtn.Data, true) }, func(h []msg) bool { return true })
		if err != nil {
			return err
		}
		h, err = t.await(walletBot, a, "cancel refusal", func(h []msg) bool {
			m, ok := lastBot(h)
			if !ok {
				return false
			}
			if bt, found := m.hasButton("بله"); found {
				_ = t.pressRaw(walletBot, a, 0, m.ID, bt.Data, false)
				return false
			}
			return strings.Contains(m.Plain(), "دیگر قابل لغو نیست")
		})
		if err != nil {
			return err
		}
		if err := r.wantBal(ctx, a, *balA-oneTON*3/2); err != nil {
			return fmt.Errorf("money returned after a refused cancel: %w", err)
		}
		revBefore, chainBefore := r.revenue(ctx), r.chain(ctx)
		hash := "e2ebots" + fmt.Sprint(time.Now().UnixNano())
		// the operator sends the payout from the deposit address, then records the hash
		if err := r.chainPayout(oneTON * 145 / 100); err != nil {
			return err
		}
		if err := r.panel.do("POST", fmt.Sprintf("/api/admin/withdrawals/%d/decide", w2.ID), map[string]any{"decision": "approve", "tx_hash": hash}, nil); err != nil {
			return fmt.Errorf("operator approve: %w", err)
		}
		w, _ := latest()
		if w.Status != walletv1.WithdrawSent || w.TxHash != hash {
			return fmt.Errorf("after approval: %+v", w)
		}
		// hold gone, payout (1.45) to chain:ton, fee (0.05) to revenue, user down by 1.5 for good
		if got := r.chain(ctx) - chainBefore; got != oneTON*145/100 {
			return fmt.Errorf("chain:ton moved %d, want +1.45 TON", got)
		}
		if got := r.revenue(ctx) - revBefore; got != oneTON*5/100 {
			return fmt.Errorf("revenue moved %d, want +0.05 TON", got)
		}
		if err := r.wantBal(ctx, a, *balA-oneTON*3/2); err != nil {
			return err
		}
		if _, err := t.await(walletBot, a, "the sent notice", anyHas("برداشت شما انجام شد", fa.Amount(oneTON*145/100, 9, "TON"), hash)); err != nil {
			return err
		}
		*balA -= oneTON * 3 / 2
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "withdraw: a rejected request returns the money and tells the user", func() error {
		if err := startWD("", ""); err != nil {
			return err
		}
		if _, err := finishWD("1", addr); err != nil {
			return err
		}
		w3, err := latest()
		if err != nil {
			return err
		}
		if err := r.wantBal(ctx, a, *balA-oneTON); err != nil {
			return err
		}
		if err := r.panel.do("POST", fmt.Sprintf("/api/admin/withdrawals/%d/decide", w3.ID), map[string]any{"decision": "reject", "reason": "آدرس صرافی کامنت می‌خواهد"}, nil); err != nil {
			return fmt.Errorf("operator reject: %w", err)
		}
		if err := r.wantBal(ctx, a, *balA); err != nil {
			return err
		}
		if w, _ := latest(); w.Status != walletv1.WithdrawRejected {
			return fmt.Errorf("status %s", w.Status)
		}
		_, err = t.await(walletBot, a, "the rejection notice", anyHas("رد شد", "آدرس صرافی کامنت می‌خواهد"))
		return err
	}); err != nil {
		return err
	}

	return r.check(sc, "statement and the withdrawal list show every posting and outcome", func() error {
		if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
			return err
		}
		h, err := t.pressAnd(walletBot, a, "صورت‌حساب", has("صورت‌حساب"))
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		for _, want := range []string{"درخواست برداشت", "برگشت برداشت"} {
			if !strings.Contains(m.Plain(), plain(want)) {
				return fmt.Errorf("statement lacks «%s»:\n%s", want, m.Plain())
			}
		}
		// older pages hold the transfers and the top-up
		for i := 0; i < 6 && !(strings.Contains(m.Plain(), plain("شارژ کیف پول")) && strings.Contains(m.Plain(), plain("به کاربر"))); i++ {
			if _, found := m.hasButton("صفحهٔ بعد"); !found {
				break
			}
			h, err = t.pressAnd(walletBot, a, "صفحهٔ بعد", has("صورت‌حساب"))
			if err != nil {
				return err
			}
			m, _ = lastBot(h)
		}
		es, err := r.statement(ctx, a)
		if err != nil {
			return err
		}
		reasons := map[string]int{}
		for _, e := range es {
			reasons[e.Reason]++
		}
		for _, want := range []string{"withdraw.hold", "withdraw.release", "p2p"} {
			if reasons[want] == 0 {
				return fmt.Errorf("ledger statement lacks %s: %v", want, reasons)
			}
		}
		// the user's own account never sees withdraw.sent (it moves the hold);
		// the outcome is in "my withdrawals".
		if err := r.toHome(walletBot, a, "یکی را انتخاب کنید"); err != nil {
			return err
		}
		if _, err := t.pressAnd(walletBot, a, "برداشت", has("کمترین مبلغ")); err != nil {
			return err
		}
		h, err = t.pressAnd(walletBot, a, "برداشت‌های من", has("برداشت"))
		if err != nil {
			return err
		}
		m, _ = lastBot(h)
		for _, want := range []string{"ارسال شد", "هش:", "رد شد · مبلغ به موجودی برگشت", "لغو شد · مبلغ به موجودی برگشت"} {
			if !strings.Contains(m.Plain(), plain(want)) {
				return fmt.Errorf("my withdrawals lacks «%s»:\n%s", want, m.Plain())
			}
		}
		return nil
	})
}
