package botui

import (
	"context"
	"strings"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
)

func TestEveryRouteHasASwitchOrAReason(t *testing.T) {
	r := New(&fakeBE{}, Config{}).Router()
	for _, p := range pbot.Uncovered(pbotv1.Wallet, r, flows, Switches) {
		t.Error(p)
	}
}

// switched is a client whose service has everything off, or everything on.
func switched(on *bool) *pbot.Client {
	c := pbot.New(pbotv1.Wallet, func(context.Context) (pbotv1.ConfigReply, error) {
		out := map[string]bool{}
		for _, k := range pbotv1.Keys(pbotv1.Wallet) {
			out[k] = *on
		}
		return pbotv1.ConfigReply{Features: out}, nil
	}, func(int64) {}, nil)
	c.Refresh(context.Background())
	return c
}

// The money routes with every switch off: nothing new starts, and everything
// that was accepted or belongs to the person still works.
func TestEverySwitchOffStrandsNoMoney(t *testing.T) {
	off := false
	r := newRig(t, Config{Switches: switched(&off), TopupAddress: testAddr})
	r.be.withdrawn = func(_, _ int64, _ int) (walletv1.WithdrawalList, error) { return walletv1.WithdrawalList{}, nil }
	r.be.statement = func(_, _ int64, _ int) (walletv1.StatementReply, error) { return walletv1.StatementReply{}, nil }

	// refused: no screen that starts something new, and nothing reaches walletd
	closed := func() (n int) {
		for _, a := range r.tg.answers() {
			if strings.Contains(a, pbot.TextStopped) || strings.Contains(a, pbot.TextOff) {
				n++
			}
		}
		return n
	}
	for i, data := range []string{"m:topup", "tp:q:5", "tp:ok:x", "m:send", "sd:ok:x", "wd:new", "wd:nomemo", "wd:ok:x"} {
		r.press(alice, data)
		for deadline := time.Now().Add(5 * time.Second); closed() <= i; time.Sleep(3 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("not refused: " + data)
			}
		}
	}
	o := r.step(1, func() { r.text(alice, "/topup") })
	has(t, o[0].Text, pbot.TextStopped)
	o = r.step(1, func() { r.text(alice, "/start topup") })
	hasNot(t, o[0].Markup, `"m:send"`, `"m:topup"`)
	has(t, o[0].Markup, `"m:bal"`, `"st:0"`, `"m:wd"`, `"tp:list"`)
	if len(r.be.p2pCalls)+len(r.be.wdCalls)+r.be.topupCalls != 0 {
		t.Fatal("a closed route reached walletd")
	}
	// open: the person's own money and what is already under way
	o = r.step(1, func() { r.press(alice, "m:bal") })
	has(t, o[0].Text, "💰 موجودی")
	r.step(1, func() { r.press(alice, "st:0") })
	o = r.step(1, func() { r.press(alice, "m:wd") })
	hasNot(t, o[0].Markup, `"wd:new"`)
	has(t, o[0].Markup, `"wl:0"`)
	r.step(1, func() { r.press(alice, "wl:0") })
	o = r.step(1, func() { r.press(alice, "wc:ask:12") })
	has(t, o[0].Markup, "wc:ok:")
}

// A confirmation whose answer was lost is retried after the switch went off:
// the same request, the same key. A withdrawal is cancelled, and both the
// result notice and the menu still arrive.
func TestARetryOfAConfirmedMoneyMoveGoesThroughWhenSwitchedOff(t *testing.T) {
	on := true
	sw := switched(&on)
	r := newRig(t, Config{Switches: sw})
	wdOK(r)
	real := r.be.withdraw
	calls := 0
	r.be.withdraw = func(key string, u int64, a moneyv1.Positive, addr, memo string) (walletv1.WithdrawReply, error) {
		if calls++; calls == 1 {
			return walletv1.WithdrawReply{}, errorsv1.New(errorsv1.CodeUnavailable, "no responders")
		}
		return real(key, u, a, addr, memo)
	}
	c := driveWithdraw(t, r, "2", testAddr, "")
	o := r.step(1, func() { r.press(alice, tokenButton(t, c.Markup, "wd:ok:")) })
	on = false
	sw.Refresh(context.Background())
	o = r.step(1, func() { r.press(alice, tokenButton(t, o[0].Markup, "wd:re:")) })
	has(t, o[0].Text, "ثبت شد")
	if len(r.be.wdCalls) != 2 || r.be.wdCalls[0].Key != r.be.wdCalls[1].Key {
		t.Fatalf("%+v", r.be.wdCalls)
	}
}

func hasNot(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(s, p) {
			t.Errorf("unexpected %q in:\n%s", p, s)
		}
	}
}

// "Bot stopped" alone leaves taking money out open; only the withdraw switch
// closes it.
func TestAStoppedBotStillTakesWithdrawals(t *testing.T) {
	c := pbot.New(pbotv1.Wallet, func(context.Context) (pbotv1.ConfigReply, error) {
		return pbotv1.ConfigReply{Features: map[string]bool{pbotv1.KeyActive: false}}, nil
	}, func(int64) {}, nil)
	c.Refresh(context.Background())
	r := newRig(t, Config{Switches: c})
	wdOK(r)
	confirm := driveWithdraw(t, r, "2", testAddr, "")
	o := r.step(1, func() { r.press(alice, tokenButton(t, confirm.Markup, "wd:ok:")) })
	has(t, o[0].Text, "ثبت شد")
}

// The join wall stands before sending money, never before one's balance or a
// withdrawal, and "I joined" goes on once the gate says so.
func TestForcedJoinWallsOnlySpending(t *testing.T) {
	in := false
	c := pbot.New(pbotv1.Wallet, func(context.Context) (pbotv1.ConfigReply, error) {
		return pbotv1.ConfigReply{Features: map[string]bool{pbotv1.KeyForceJoin: true}, Join: true}, nil
	}, func(int64) {}, nil).WithGate(func(context.Context, int64) (pbotv1.GateReply, error) {
		return pbotv1.GateReply{Open: in, Items: []pbotv1.GateItem{{Title: "کانال ما", URL: "https://t.me/+abc"}}}, nil
	})
	c.Refresh(context.Background())
	r := newRig(t, Config{Switches: c, TopupAddress: testAddr})
	r.be.statement = func(_, _ int64, _ int) (walletv1.StatementReply, error) { return walletv1.StatementReply{}, nil }
	o := r.step(1, func() { r.press(alice, "m:send") })
	has(t, o[0].Text, pbot.TextJoin)
	has(t, o[0].Markup, "https://t.me/+abc", `"jn:"`)
	o = r.step(1, func() { r.press(alice, "m:bal") })
	has(t, o[0].Text, "💰 موجودی")
	o = r.step(1, func() { r.press(alice, "wd:new") })
	hasNot(t, o[0].Markup, `"jn:"`)
	in = true
	o = r.step(1, func() { r.press(alice, "jn:") })
	has(t, o[0].Markup, `"m:bal"`)
}
