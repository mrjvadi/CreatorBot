package botui

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

func sentNotice(id, user int64) walletv1.Notice {
	return walletv1.Notice{ID: id, TelegramID: user, Kind: walletv1.NoticeWithdrawSent, Attempts: 1, Payload: walletv1.NoticePayload{
		WithdrawalID: 12, Amount: ton(2e9), Fee: ton(5e7), Payout: ton(1_950_000_000), TxHash: "ab12cd<>"}}
}

func rejectedNotice(id, user int64, reason string) walletv1.Notice {
	return walletv1.Notice{ID: id, TelegramID: user, Kind: walletv1.NoticeWithdrawRejected, Attempts: 1, Payload: walletv1.NoticePayload{
		WithdrawalID: 13, Amount: ton(3e9), Fee: ton(5e7), Payout: ton(2_950_000_000), Reason: reason}}
}

func notifierFor(r *rig) *Notifier {
	return &Notifier{BE: r.be, Out: &botkit.Sender{API: r.tg.cl}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wait: 10 * time.Millisecond, Pace: time.Millisecond}
}

func TestSentNoticeTellsAmountHashAndHowToCheck(t *testing.T) {
	r := newRig(t, Config{})
	r.be.pending = []walletv1.Notice{sentNotice(1, alice)}
	if n := notifierFor(r).Once(context.Background()); n != 1 {
		t.Fatal(n)
	}
	o := r.tg.outs()
	if len(o) != 1 || o[0].Chat != alice {
		t.Fatalf("%+v", o)
	}
	has(t, o[0].Text, "برداشت 2 TON ارسال شد", "1.95 TON", "<code>ab12cd&lt;&gt;</code>", "جستجو کنید")
	lacks(t, strings.ReplaceAll(o[0].Text, "ab12cd", ""), "12")
	has(t, o[0].Markup, "wl:0", "برداشت‌های من", `"copy_text":{"text":"ab12cd\u003c\u003e"}`)
	if len(r.be.acks) != 1 || r.be.acks[0] != (ack{1, walletv1.OutcomeDelivered}) {
		t.Fatalf("%+v", r.be.acks)
	}
}

func TestRejectedNoticeEscapesTheOperatorsReasonAndSaysTheMoneyIsBack(t *testing.T) {
	r := newRig(t, Config{})
	r.be.pending = []walletv1.Notice{rejectedNotice(2, alice, `آدرس <a href="http://evil">اشتباه</a> & بد`)}
	notifierFor(r).Once(context.Background())
	o := r.tg.outs()
	has(t, o[0].Text, "برداشت 3 TON رد شد", "به موجودی شما برگشت", "3 TON", "🔴 رد شد",
		`&lt;a href="http://evil"&gt;اشتباه&lt;/a&gt; &amp; بد`)
	lacks(t, o[0].Text, `<a href`)
	// no reason given: the line is simply absent
	r.be.pending = []walletv1.Notice{rejectedNotice(3, alice, "")}
	notifierFor(r).Once(context.Background())
	lacks(t, r.tg.outs()[1].Text, "دلیل")
}

func TestABlockedOrGoneUserIsDeadNotRetried(t *testing.T) {
	r := newRig(t, Config{})
	r.tg.failTo[alice] = true // 403: blocked the bot
	r.tg.failAs[bob] = 400    // 400: chat not found
	r.be.pending = []walletv1.Notice{sentNotice(1, alice), rejectedNotice(2, bob, "x")}
	notifierFor(r).Once(context.Background())
	want := []ack{{1, walletv1.OutcomeDead}, {2, walletv1.OutcomeDead}}
	if len(r.be.acks) != 2 || r.be.acks[0] != want[0] || r.be.acks[1] != want[1] {
		t.Fatalf("%+v", r.be.acks)
	}
}

func TestANetworkOrServerFailureIsRetried(t *testing.T) {
	r := newRig(t, Config{})
	r.tg.failAs[alice] = 500
	r.be.pending = []walletv1.Notice{sentNotice(1, alice)}
	notifierFor(r).Once(context.Background())
	if len(r.be.acks) != 1 || r.be.acks[0] != (ack{1, walletv1.OutcomeRetry}) {
		t.Fatalf("%+v", r.be.acks)
	}
	// and a plain transport error, and a 429, the same
	for _, err := range []error{errors.New("dial tcp: connection refused"), &tg.APIError{Method: "sendMessage", Code: 429, RetryAfter: time.Hour}, context.DeadlineExceeded} {
		if got := classifySend(err); got != walletv1.OutcomeRetry {
			t.Errorf("%v classified %s", err, got)
		}
	}
	if classifySend(&tg.APIError{Code: 403}) != walletv1.OutcomeDead || classifySend(&tg.APIError{Code: 400, Description: "chat not found"}) != walletv1.OutcomeDead {
		t.Error("unreachable user not dead")
	}
	if classifySend(&tg.APIError{Code: 400, Description: "message is too long"}) != walletv1.OutcomeRetry {
		t.Error("other 400s are not a dead user")
	}
}

func TestAClaimOrAckFailureNeverKillsTheLoop(t *testing.T) {
	r := newRig(t, Config{})
	r.be.noticeClaimErr = errorsv1.New(errorsv1.CodeUnavailable, "walletd down")
	n := notifierFor(r)
	if n.Once(context.Background()) != 0 {
		t.Fatal("claimed on error")
	}
	r.be.noticeClaimErr = nil
	r.be.ackErr = errorsv1.New(errorsv1.CodeDeadlineExceeded, "late")
	r.be.pending = []walletv1.Notice{sentNotice(1, alice)}
	if n.Once(context.Background()) != 1 { // message went out; ack failed; no panic
		t.Fatal("not delivered")
	}
	if len(r.tg.outs()) != 1 {
		t.Fatal("message not sent")
	}
}

func TestUnknownKindIsGivenUpOn(t *testing.T) {
	r := newRig(t, Config{})
	r.be.pending = []walletv1.Notice{{ID: 9, TelegramID: alice, Kind: "future_kind"}}
	notifierFor(r).Once(context.Background())
	if len(r.tg.outs()) != 0 || len(r.be.acks) != 1 || r.be.acks[0].Outcome != walletv1.OutcomeDead {
		t.Fatalf("%+v %+v", r.tg.outs(), r.be.acks)
	}
}

type panicMsgr struct{}

func (panicMsgr) SendScreen(context.Context, int64, botkit.Screen, any) (tg.Message, error) {
	panic("boom")
}

func TestTheLoopSurvivesAPanicAndStopsCleanlyOnShutdown(t *testing.T) {
	r := newRig(t, Config{})
	r.be.pending = []walletv1.Notice{sentNotice(1, alice)}
	n := notifierFor(r)
	n.Out = panicMsgr{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { n.Run(ctx); close(done) }()
	time.Sleep(60 * time.Millisecond) // several rounds, the first panics
	select {
	case <-done:
		t.Fatal("the loop died on a panic")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("did not stop on shutdown")
	}
}

func TestTheLoopDeliversEndToEndAndKeepsPace(t *testing.T) {
	r := newRig(t, Config{})
	r.be.pending = []walletv1.Notice{sentNotice(1, alice), rejectedNotice(2, bob, "r"), sentNotice(3, alice)}
	n := notifierFor(r)
	n.Pace = 40 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t0 := time.Now()
	go func() { n.Run(ctx); close(done) }()
	r.tg.waitOuts(3)
	if el := time.Since(t0); el < 70*time.Millisecond {
		t.Errorf("3 sends in %v: no pacing", el)
	}
	waitCond(t, func() bool { r.be.mu.Lock(); defer r.be.mu.Unlock(); return len(r.be.acks) == 3 })
	cancel()
	<-done
}

func TestNoticeTextHasNoLatinWordsAndEscapesEverything(t *testing.T) {
	for _, it := range []walletv1.Notice{sentNotice(1, 1), rejectedNotice(2, 1, "دلیل")} {
		screen, ok := NoticeScreen(it)
		if !ok {
			t.Fatal("unknown kind")
		}
		checkText(t, screen.HTML())
	}
	var _ = moneyv1.AssetTON
	var _ = strings.Contains
}

func TestRefundNoticeSaysTheAmountAndNothingElse(t *testing.T) {
	r := newRig(t, Config{})
	r.be.pending = []walletv1.Notice{{ID: 4, TelegramID: alice, Kind: walletv1.NoticeRefund, Attempts: 1,
		Payload: walletv1.NoticePayload{Amount: ton(2e9), Reason: "operator only"}}}
	notifierFor(r).Once(context.Background())
	o := r.tg.outs()
	has(t, o[0].Text, "مبلغی به کیف پول شما برگشت", "2 TON")
	lacks(t, o[0].Text, "operator only")
	has(t, o[0].Markup, "m:home")
	lacks(t, o[0].Markup, "wl:0")
}
