package chat_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

// Good costs 300000 nano-USD; at 1.5 markup and 2 USD per TON that is 225000
// nano-TON.
const goodPrice = 225_000

func TestAChatIsChargedTheRealCostTimesMarkupAtTheRate(t *testing.T) {
	w := newWorld(t)
	r := w.must(w.request("bot-a", "k1"))
	if r.Text != "answer-text" || r.PriceNano != goodPrice || r.Usage.InputTokens != 100 || r.Usage.OutputTokens != 50 {
		t.Fatalf("%+v", r)
	}
	if w.charged() != goodPrice || w.wallet.Held() != ton/10 {
		t.Fatalf("charged %d held %d", w.charged(), w.wallet.Held())
	}
	w.settleAll()
	left, _ := w.wallet.Balance(context.Background(), alice)
	if w.wallet.Revenue() != goodPrice || w.wallet.Held() != 0 || left != 10*ton-goodPrice {
		t.Fatalf("revenue %d held %d left %d", w.wallet.Revenue(), w.wallet.Held(), left)
	}
}

func TestAFractionOfANanoIsChargedAsOne(t *testing.T) {
	w := newWorld(t)
	w.up.Answer(200, `{"choices":[{"finish_reason":"stop","message":{"content":"x"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"cost":1e-12}}`)
	if r := w.must(w.request("bot-a", "k1")); r.PriceNano != 1 {
		t.Fatalf("price %d", r.PriceNano)
	}
}

func TestConcurrentCallsCannotSpendPastTheBalance(t *testing.T) {
	w := newWorld(t)
	// The most one call can cost is about 1.6 million nano-TON; give room for 4.
	const balance = 7_000_000
	w.wallet.Set(alice, balance)
	release := w.up.Block()
	var (
		wg           sync.WaitGroup
		ok, refused  atomic.Int64
		insufficient atomic.Int64
	)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.ask(w.request("bot-a", "k"+string(rune('a'+i))))
			switch {
			case err == nil:
				ok.Add(1)
			case reason(err) == aiv1.ReasonInsufficientBalance:
				insufficient.Add(1)
				refused.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	// Every call is either upstream or refused before any answer arrives.
	for deadline := time.Now().Add(20 * time.Second); w.up.Calls()+int(refused.Load()) < 20; {
		if time.Now().After(deadline) {
			t.Fatalf("calls %d refused %d", w.up.Calls(), refused.Load())
		}
		<-time.After(10 * time.Millisecond)
	}
	inFlight := w.query(`select coalesce(sum(reserved),0)::bigint from holds`)
	if inFlight > balance || w.wallet.Held() > balance {
		t.Fatalf("reserved %d held %d of %d", inFlight, w.wallet.Held(), balance)
	}
	release()
	wg.Wait()
	if ok.Load() == 0 || insufficient.Load() == 0 || int(ok.Load()) != w.up.Calls() {
		t.Fatalf("ok %d insufficient %d upstream %d", ok.Load(), insufficient.Load(), w.up.Calls())
	}
	w.settleAll()
	if w.wallet.Revenue() != w.charged() || w.wallet.Revenue() > balance {
		t.Fatalf("revenue %d ledger %d", w.wallet.Revenue(), w.charged())
	}
}

func TestWithNoMoneyNothingIsSentUpstream(t *testing.T) {
	w := newWorld(t)
	w.wallet.Set(alice, 1000)
	_, err := w.ask(w.request("bot-a", "k1"))
	if reason(err) != aiv1.ReasonInsufficientBalance || w.up.Calls() != 0 {
		t.Fatalf("%v, %d calls", err, w.up.Calls())
	}
	w.wallet.Set(alice, 10*ton)
	w.must(w.request("bot-a", "k1")) // the refusal did not use up the key
}

func TestABalanceBelowAStepStillBuysASmallCall(t *testing.T) {
	w := newWorld(t)
	w.wallet.Set(alice, 3_000_000)
	w.must(w.request("bot-a", "k1"))
	w.must(w.request("bot-a", "k2"))
	w.settleAll()
	if left, _ := w.wallet.Balance(context.Background(), alice); left != 3_000_000-2*goodPrice {
		t.Fatalf("left %d", left)
	}
}

func TestTheSameKeyInParallelIsOneCallAndOneCharge(t *testing.T) {
	w := newWorld(t)
	release := w.up.Block()
	var wg sync.WaitGroup
	var ok, waiting atomic.Int64
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.ask(w.request("bot-a", "same"))
			switch {
			case err == nil:
				ok.Add(1)
			case reason(err) == aiv1.ReasonInProgress:
				waiting.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	for waiting.Load() < 11 {
		<-time.After(5 * time.Millisecond)
	}
	release()
	wg.Wait()
	if w.up.Calls() != 1 || ok.Load() != 1 || w.query(`select count(*) from ledger`) != 1 || w.charged() != goodPrice {
		t.Fatalf("calls %d ok %d charged %d", w.up.Calls(), ok.Load(), w.charged())
	}
}

func TestARepeatedKeyGetsTheSameAnswerForFreeAndAfterARestartNoSecondCharge(t *testing.T) {
	w := newWorld(t)
	first := w.must(w.request("bot-a", "k1"))
	again := w.must(w.request("bot-a", "k1"))
	if !again.Replayed || again.Text != first.Text || again.PriceNano != first.PriceNano {
		t.Fatalf("%+v", again)
	}
	other := w.request("bot-a", "k1")
	other.Messages[0].Content = "another question"
	if _, err := w.ask(other); reason(err) != aiv1.ReasonKeyReused {
		t.Fatal(err)
	}
	w.restart()
	if _, err := w.ask(w.request("bot-a", "k1")); reason(err) != aiv1.ReasonAnswerUnavailable {
		t.Fatal(err)
	}
	if w.up.Calls() != 1 || w.charged() != goodPrice {
		t.Fatalf("calls %d charged %d", w.up.Calls(), w.charged())
	}
}

func TestACrashBetweenAnswerAndChargeNeverCallsOrChargesAgain(t *testing.T) {
	w := newWorld(t)
	if _, err := w.svc.Chat(context.Background(), w.request("bot-a", "k1")); err != nil {
		t.Fatal(err)
	}
	// The process dies here: the reply is never recorded.
	w.restart()
	if _, err := w.ask(w.request("bot-a", "k1")); reason(err) != aiv1.ReasonInProgress {
		t.Fatal(err)
	}
	w.advance(4 * time.Minute)
	w.sweep()
	if _, err := w.ask(w.request("bot-a", "k1")); reason(err) != aiv1.ReasonOutcomeUnknown {
		t.Fatal(err)
	}
	cost := w.query(`select sum(cost_nusd)::bigint from ledger where kind='lost'`)
	if w.up.Calls() != 1 || w.charged() != 0 || w.lost() != 1 || cost <= 0 {
		t.Fatalf("calls %d charged %d lost %d cost %d", w.up.Calls(), w.charged(), w.lost(), cost)
	}
	w.settleAll()
	if left, _ := w.wallet.Balance(context.Background(), alice); left != 10*ton {
		t.Fatalf("the owner paid for an answer they did not get: %d", left)
	}
}

func TestAReplyThatDidNotLeaveOrLeftTooLateIsNotCharged(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	d, err := w.svc.Chat(ctx, w.request("bot-a", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Done(ctx, false); err != nil {
		t.Fatal(err)
	}
	late, err := w.svc.Chat(ctx, w.request("bot-a", "k2"))
	if err != nil {
		t.Fatal(err)
	}
	if late.Expired() {
		t.Fatal("expired at once")
	}
	w.advance(2 * time.Minute)
	if !late.Expired() {
		t.Fatal("not expired after the caller's timeout")
	}
	if err := late.Done(ctx, false); err != nil {
		t.Fatal(err)
	}
	if w.charged() != 0 || w.lost() != 2 {
		t.Fatalf("charged %d lost %d", w.charged(), w.lost())
	}
	if _, err := w.ask(w.request("bot-a", "k1")); reason(err) != aiv1.ReasonOutcomeUnknown {
		t.Fatal(err)
	}
}

func TestAHoldIsCapturedForWhatWasUsedAfterAnHour(t *testing.T) {
	w := newWorld(t)
	w.must(w.request("bot-a", "k1"))
	w.must(w.request("bot-a", "k2"))
	if w.query(`select count(*) from holds`) != 1 {
		t.Fatal("small calls must share a hold")
	}
	w.sweep()
	if w.wallet.Revenue() != 0 {
		t.Fatal("captured before it was due")
	}
	w.advance(time.Hour)
	w.settings(defaults())
	w.must(w.request("bot-a", "k3")) // the old hold takes no more
	if w.query(`select count(*) from holds`) != 2 {
		t.Fatal("a due hold took a new call")
	}
	w.sweep()
	if w.wallet.Revenue() != 2*goodPrice || w.wallet.Held() != ton/10 {
		t.Fatalf("revenue %d held %d", w.wallet.Revenue(), w.wallet.Held())
	}
}

func TestAHoldWithNoRoomForTheNextCallIsCapturedAtOnce(t *testing.T) {
	w := newWorld(t)
	w.step = 2_000_000
	w.restart()
	for _, k := range []string{"a", "b", "c", "d"} {
		w.must(w.request("bot-a", k))
	}
	if w.wallet.Revenue() != 2*goodPrice || w.wallet.Held() != w.step {
		t.Fatalf("captured %d, held %d", w.wallet.Revenue(), w.wallet.Held())
	}
}

func TestAHoldNobodyUsedIsReleased(t *testing.T) {
	w := newWorld(t)
	w.up.Answer(400, `{}`)
	_, _ = w.ask(w.request("bot-a", "k1"))
	w.settleAll()
	if left, _ := w.wallet.Balance(context.Background(), alice); left != 10*ton || w.wallet.Held() != 0 {
		t.Fatalf("left %d", left)
	}
}

func TestACaptureTheWalletDidNotAnswerIsTriedAgain(t *testing.T) {
	w := newWorld(t)
	w.must(w.request("bot-a", "k1"))
	w.advance(2 * time.Hour)
	w.wallet.SetDown(true)
	if err := w.svc.Sweep(context.Background()); err == nil {
		t.Fatal("a failed capture must be reported")
	}
	w.wallet.SetDown(false)
	w.sweep()
	if w.wallet.Revenue() != goodPrice {
		t.Fatalf("revenue %d", w.wallet.Revenue())
	}
}

func TestCapturesEqualTheLedgerAndADifferenceIsReported(t *testing.T) {
	w := newWorld(t)
	for i, k := range []string{"a", "b", "c", "d", "e", "f"} {
		if i == 3 {
			w.up.Answer(500, `{}`)
		}
		_, _ = w.ask(w.request([]string{"bot-a", "bot-b"}[i%2], k))
	}
	w.settleAll()
	if w.wallet.Revenue() != w.charged() || w.charged() != 3*goodPrice {
		t.Fatalf("revenue %d ledger %d", w.wallet.Revenue(), w.charged())
	}
	if n, err := w.st.Mismatches(context.Background()); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	w.query(`with u as (update holds set captured = captured + 1 returning 1) select count(*) from u`)
	if err := w.svc.Sweep(context.Background()); err == nil {
		t.Fatal("a mismatch went unnoticed")
	}
}
