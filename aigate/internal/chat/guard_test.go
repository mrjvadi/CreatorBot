package chat_test

import (
	"context"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/aigate/internal/platform"
)

func (w *world) refused(req aiv1.ChatRequest, want string) {
	w.t.Helper()
	_, err := w.ask(req)
	if reason(err) != want || w.up.Calls() != 0 {
		w.t.Fatalf("want %s, got %v (%d calls)", want, err, w.up.Calls())
	}
}

func TestAStaleOrMissingRateStopsCalls(t *testing.T) {
	w := newWorld(t)
	w.advance(time.Hour + time.Second)
	w.refused(w.request("bot-a", "k1"), aiv1.ReasonRateUnavailable)
	s, err := w.svc.Status(context.Background(), aiv1.StatusRequest{InstanceAuth: w.auth("bot-a")})
	if err != nil || s.PricesAvailable || s.Models[0].InputNanoPerMTok != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	v := defaults()
	v.RateNanoUSDPerTON = 0
	w.settings(v)
	w.refused(w.request("bot-a", "k1"), aiv1.ReasonRateUnavailable)
}

func TestAnOverflowingPriceIsRefused(t *testing.T) {
	w := newWorld(t)
	v := defaults()
	v.RateNanoUSDPerTON, v.MarkupBP = 1, 1_000_000
	v.PlatformDayCeilingNanoUSD = math.MaxInt64
	w.settings(v)
	m := model("huge", "or")
	m.InputNanoUSDPerMTok, m.OutputNanoUSDPerMTok = aiv1.MaxNanoUSDPerMTok, aiv1.MaxNanoUSDPerMTok
	w.save(m)
	req := w.request("bot-a", "k1")
	req.Model = "huge"
	if _, err := w.ask(req); err == nil || w.up.Calls() != 0 {
		t.Fatalf("%v", err)
	}
}

func TestTheCallMustNameAKnownPricedEnabledModel(t *testing.T) {
	w := newWorld(t)
	off := model("off", "or")
	off.Enabled = false
	w.save(off)
	for _, alias := range []string{"nope", "off"} {
		req := w.request("bot-a", "k-"+alias)
		req.Model = alias
		w.refused(req, aiv1.ReasonUnknownModel)
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, w.db.OwnerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	_, err = c.Exec(ctx, `insert into models (alias, upstream, model, in_nusd_mtok, out_nusd_mtok, max_output, enabled)
		values ('unpriced', 'or', 'm', 0, 1, 100, true)`)
	if err == nil {
		t.Fatal("the database accepted a model without a price")
	}
}

func TestThePlatformCeilingStopsEveryCustomer(t *testing.T) {
	w := newWorld(t)
	v := defaults()
	// Room for two reservations of about 2.2 million nano-USD.
	v.PlatformDayCeilingNanoUSD = 5_000_000
	w.settings(v)
	release := w.up.Block()
	var wg sync.WaitGroup
	var ok, capped atomic.Int64
	for i, bot := range []string{"bot-a", "bot-b", "bot-a", "bot-b", "bot-a", "bot-b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.ask(w.request(bot, "k"+string(rune('a'+i))))
			switch {
			case err == nil:
				ok.Add(1)
			case reason(err) == aiv1.ReasonPlatformCeiling:
				capped.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	for capped.Load() < 4 {
		<-time.After(5 * time.Millisecond)
	}
	release()
	wg.Wait()
	if ok.Load() != 2 || w.up.Calls() != 2 {
		t.Fatalf("ok %d calls %d", ok.Load(), w.up.Calls())
	}
	if spent := w.query(`select cost_nusd from day_spend`); spent != 600_000 {
		t.Fatalf("the day counts what was spent, not what was reserved: %d", spent)
	}
}

func TestAZeroCeilingRefusesEverything(t *testing.T) {
	w := newWorld(t)
	v := defaults()
	v.PlatformDayCeilingNanoUSD = 0
	w.settings(v)
	w.refused(w.request("bot-a", "k1"), aiv1.ReasonPlatformCeiling)
}

func TestTheOwnersDailyLimitAndTheMinuteRate(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.svc.OwnerSet(ctx, aiv1.OwnerSetRequest{Owner: aiv1.Owner{Instance: "bot-a", User: alice}, Enabled: true, DailyLimitNano: 2_000_000}); err != nil {
		t.Fatal(err)
	}
	w.must(w.request("bot-a", "k1"))
	w.must(w.request("bot-a", "k2"))
	calls := w.up.Calls()
	if _, err := w.ask(w.request("bot-a", "k3")); reason(err) != aiv1.ReasonDailyLimit || w.up.Calls() != calls {
		t.Fatal(err)
	}
	v := defaults()
	v.RequestsPerMinute = 2
	w.settings(v)
	w.must(w.request("bot-b", "k1"))
	w.must(w.request("bot-b", "k2"))
	_, err := w.ask(w.request("bot-b", "k3"))
	if reason(err) != aiv1.ReasonRateLimited || !errorsv1.IsRetryable(err) {
		t.Fatal(err)
	}
	w.advance(time.Minute)
	w.must(w.request("bot-b", "k3"))
}

func TestAnInstanceCannotBorrowAnotherPayerOrReadAnotherUse(t *testing.T) {
	w := newWorld(t)
	forged := w.request("bot-b", "k1")
	forged.Instance = "bot-a"
	w.refused(forged, aiv1.ReasonBadInstanceKey)
	unknown := w.request("bot-a", "k1")
	unknown.Instance = "bot-z"
	w.refused(unknown, aiv1.ReasonBadInstanceKey)

	w.must(w.request("bot-a", "k1"))
	if w.query(`select count(*) from ledger where payer = $1`, alice) != 1 {
		t.Fatal("the payer is creator's owner of the instance")
	}
	// Another bot may use the same key without seeing the first one's answer.
	r := w.must(w.request("bot-b", "k1"))
	if r.Replayed || w.query(`select count(*) from ledger where payer = $1`, bob) != 1 {
		t.Fatalf("%+v", r)
	}
	ctx := context.Background()
	st, err := w.svc.Status(ctx, aiv1.StatusRequest{InstanceAuth: w.auth("bot-b")})
	if err != nil || st.MonthCalls != 1 || st.MonthNano != goodPrice {
		t.Fatalf("%+v %v", st, err)
	}
	for _, call := range []func(aiv1.Owner) error{
		func(o aiv1.Owner) error {
			_, err := w.svc.OwnerStatus(ctx, aiv1.OwnerStatusRequest{Owner: o})
			return err
		},
		func(o aiv1.Owner) error {
			_, err := w.svc.OwnerSet(ctx, aiv1.OwnerSetRequest{Owner: o, Enabled: true, NewKey: true})
			return err
		},
	} {
		if errorsv1.CodeOf(call(aiv1.Owner{Instance: "bot-a", User: bob})) != errorsv1.CodeNotFound {
			t.Fatal("bob reached alice's bot")
		}
	}
	w.must(w.request("bot-a", "k2")) // alice's key still works
}

func TestABotThatChangesOwnerBillsTheNewOwnerAndHidesTheOldUse(t *testing.T) {
	w := newWorld(t)
	w.must(w.request("bot-a", "k1"))
	w.creator.Add("bot-a", "user:3")
	w.wallet.Set("user:3", 10*ton)
	s, err := w.svc.Status(context.Background(), aiv1.StatusRequest{InstanceAuth: w.auth("bot-a")})
	if err != nil || s.MonthCalls != 0 {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestAIIsOffUntilTheOwnerTurnsItOnAndTheOperatorCanStopAll(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.creator.Add("bot-c", alice)
	s, err := w.svc.OwnerStatus(ctx, aiv1.OwnerStatusRequest{Owner: aiv1.Owner{Instance: "bot-c", User: alice}})
	if err != nil || s.On || len(s.Models) != 2 {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := w.svc.OwnerSet(ctx, aiv1.OwnerSetRequest{Owner: aiv1.Owner{Instance: "bot-a", User: alice}}); err != nil {
		t.Fatal(err)
	}
	w.refused(w.request("bot-a", "k1"), aiv1.ReasonAIOff)
	v := defaults()
	v.Enabled = false
	w.settings(v)
	w.refused(w.request("bot-b", "k1"), aiv1.ReasonAIOff)
	// The owner's screen tells their switch apart from the operator's.
	s, err = w.svc.OwnerStatus(ctx, aiv1.OwnerStatusRequest{Owner: aiv1.Owner{Instance: "bot-b", User: bob}})
	if err != nil || s.On || !s.Enabled || s.ServiceOn {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestANewKeyReplacesTheOldOneAndAStoppedBotIsRefused(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	old := w.request("bot-a", "k1")
	r, err := w.svc.OwnerSet(ctx, aiv1.OwnerSetRequest{Owner: aiv1.Owner{Instance: "bot-a", User: alice}, Enabled: true, NewKey: true})
	if err != nil || r.InstanceKey == "" || r.InstanceKey == old.InstanceKey {
		t.Fatal(err)
	}
	w.refused(old, aiv1.ReasonBadInstanceKey)
	again, err := w.svc.OwnerSet(ctx, aiv1.OwnerSetRequest{Owner: aiv1.Owner{Instance: "bot-a", User: alice}, Enabled: true})
	if err != nil || again.InstanceKey != "" {
		t.Fatal("a key was issued without being asked for")
	}
	w.creator.Put("bot-b", platform.Instance{Owner: bob})
	w.refused(w.request("bot-b", "k1"), aiv1.ReasonInstanceNotRunning)
}

func TestAnOversizedRequestIsRefused(t *testing.T) {
	w := newWorld(t)
	req := w.request("bot-a", "k1")
	req.Messages[0].Content = strings.Repeat("a", aiv1.MaxRequestBytes)
	w.refused(req, aiv1.ReasonTooLarge)
}

func TestTheOutputIsCappedByTheAlias(t *testing.T) {
	w := newWorld(t)
	req := w.request("bot-a", "k1")
	req.MaxOutputTokens = 1_000_000
	w.must(req)
	if w.up.Last()["max_completion_tokens"].(float64) != 1000 {
		t.Fatalf("%v", w.up.Last())
	}
}

func TestTheLedgerCannotBeRewritten(t *testing.T) {
	w := newWorld(t)
	w.must(w.request("bot-a", "k1"))
	ctx := context.Background()
	for _, dsn := range []string{w.db.OwnerDSN, w.db.AppDSN} {
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{`update ledger set price = 0`, `delete from ledger`} {
			if _, err := c.Exec(ctx, q); err == nil {
				t.Errorf("%s succeeded", q)
			}
		}
		_ = c.Close(ctx)
	}
}

func TestNoKeyOrMessageTextReachesTheLogsOrErrors(t *testing.T) {
	w := newWorld(t)
	var errs []string
	for i, c := range []struct {
		status int
		body   string
	}{{200, `{"choices":[{"message":{"content":"answer-text"}}]}`}, {500, `upstream-says sk-upstream-secret private-question`},
		{400, `{"error":{"message":"private-question"}}`}, {200, `private-question`}, {200, ``}} {
		w.up.Answer(c.status, c.body)
		_, err := w.ask(w.request("bot-a", "k"+string(rune('a'+i))))
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	w.wallet.SetDown(true)
	w.advance(2 * time.Hour)
	_ = w.svc.Sweep(context.Background())
	all := w.logs.String() + strings.Join(errs, " ")
	if len(errs) != 5 || !strings.Contains(all, "upstream call failed") {
		t.Fatalf("the test did not exercise the failures: %d", len(errs))
	}
	for _, secret := range []string{"private-question", "answer-text", "sk-upstream", "sk-router", "upstream-says", w.keys["bot-a"]} {
		if strings.Contains(all, secret) {
			t.Errorf("%q leaked", secret)
		}
	}
}
