package payments_test

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/plain"
)

func onlineBot(t *testing.T, f *fake) (paytest.DB, *paytest.Bot) {
	t.Helper()
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{Drivers: []gateway.Driver{f}, PublicURL: "https://bot.example/"})
	b.On(payments.FeatureOnline)
	b.Save(payments.MethodInput{Kind: f.info.Kind, Values: map[string]string{"key": "secret-key"}})
	return db, b
}

func paidVerdict() gateway.Verdict { return gateway.Verdict{State: gateway.Paid} }

func payment(t *testing.T, b *paytest.Bot, id int64) payments.Payment {
	t.Helper()
	p, err := b.Payment(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOnlinePaymentsAreOffUntilTheSwitch(t *testing.T) {
	db := paytest.New(t)
	f := newFake("fake")
	b := db.Bot("i1", paytest.Opts{Drivers: []gateway.Driver{f}})
	b.Save(payments.MethodInput{Kind: "fake", Values: map[string]string{"key": "k"}})
	o := b.Order(1, 5000)
	if c, _, err := b.Choices(ctx, o.Ref(), 1); err != nil || len(c) != 0 {
		t.Fatalf("%v %v", c, err)
	}
	if _, err := b.Open(ctx, o.Ref(), 1, "fake"); !errors.Is(err, payments.ErrNotOffered) {
		t.Fatal(err)
	}
}

func TestOnePageAndItsTimes(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	o := b.Order(1, 5000)
	together(6, func(int) {
		if _, err := b.Open(ctx, o.Ref(), 1, "fake"); err != nil && !errors.Is(err, payments.ErrBusy) {
			t.Error(err)
		}
	})
	first := open(t, b, o, "fake")
	if opens, _ := f.counts(); opens != 1 || first.URL != "https://pay.example/p/1" {
		t.Fatalf("pages %d url %s", opens, first.URL)
	}
	ord := f.opens[0]
	if ord.Toman != 5000 || ord.UserID != 1 || !strings.HasPrefix(ord.ReturnURL, "https://bot.example/pay/r/") ||
		!strings.HasPrefix(ord.WebhookURL, "https://bot.example/pay/h/fake/") {
		t.Fatalf("%+v", ord)
	}
	// after the page ended a new one is opened, but only after asking
	b.Clock.Add(21 * time.Minute)
	second := open(t, b, o, "fake")
	if opens, checks := f.counts(); opens != 2 || checks != 1 || second.Payment.ID == first.Payment.ID {
		t.Fatalf("opens %d checks %d", opens, checks)
	}
	// the old page stays asked about until its own time ends
	if got := payment(t, b, first.Payment.ID); got.State != payments.Open {
		t.Fatal(got.State)
	}
	// and when the old one turns out paid there is no new page
	b.Clock.Add(21 * time.Minute)
	f.answers = func(o gateway.Opened) (gateway.Verdict, error) {
		if o.Order.ID == f.order(1) {
			return paidVerdict(), nil
		}
		return gateway.Verdict{State: gateway.Waiting}, nil
	}
	third := open(t, b, o, "fake")
	if opens, _ := f.counts(); opens != 2 || third.Payment.State != payments.Paid || b.Times(o) != 1 {
		t.Fatalf("opens %d %+v", opens, third)
	}
}

func TestAReturnOnlyMakesUsAsk(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	o := b.Order(1, 5000)
	p := open(t, b, o, "fake").Payment
	tok := f.opens[0].ReturnURL[strings.LastIndex(f.opens[0].ReturnURL, "/")+1:]
	r := httptest.NewRequest(http.MethodGet, "/pay/r/x?status=OK&paid=1", nil)
	got, err := b.Return(ctx, tok, r)
	if err != nil || got.State != payments.Open || b.Times(o) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := b.Return(ctx, "nobody", r); !errors.Is(err, payments.ErrNotFound) {
		t.Fatal(err)
	}
	f.say(paidVerdict())
	if got, err = b.Return(ctx, tok, r); err != nil || got.State != payments.Paid || b.Times(o) != 1 || got.ID != p.ID {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestCallbackJobAndButtonSettleOnce(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	o := b.Order(1, 5000)
	p := open(t, b, o, "fake").Payment
	f.say(paidVerdict())
	f.delay = 20 * time.Millisecond
	b.Clock.Add(4 * time.Minute)
	together(9, func(i int) {
		var err error
		switch i % 3 {
		case 0:
			b.Tick(ctx)
		case 1:
			err = b.Webhook(ctx, "fake", publicID(t, b, "fake"), hook(""), hookBody(f.opens[0].ID, gateway.Paid, 0))
		default:
			_, err = b.Check(ctx, p.ID)
		}
		if err != nil && !errors.Is(err, payments.ErrBusy) {
			t.Error(err)
		}
	})
	if b.Times(o) != 1 || payment(t, b, p.ID).State != payments.Paid || b.Balance(1) != 0 {
		t.Fatalf("delivered %d", b.Times(o))
	}
}

func hook(sig string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/pay/h", nil)
	r.Header.Set("X-Sig", sig)
	return r
}

func hookBody(order string, s gateway.State, toman int64) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"order":%q,"state":%d,"toman":%d}`, order, s, toman)
	return b.Bytes()
}

func publicID(t *testing.T, b *paytest.Bot, kind string) string {
	m, err := b.Method(ctx, kind)
	if err != nil {
		t.Error(err)
	}
	return m.PublicID
}

func TestAForgedOrUnsignedWebhookIsNeverProof(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	o := b.Order(1, 5000)
	p := open(t, b, o, "fake").Payment
	id := f.opens[0].ID
	// signed, but the provider answers questions: only its answer counts
	if err := b.Webhook(ctx, "fake", publicID(t, b, "fake"), hook("secret-key"), hookBody(id, gateway.Paid, 5000)); err != nil {
		t.Fatal(err)
	}
	if err := b.Webhook(ctx, "fake", publicID(t, b, "fake"), hook("wrong"), hookBody(id, gateway.Paid, 5000)); !errors.Is(err, payments.ErrInvalid) {
		t.Fatal(err)
	}
	if err := b.Webhook(ctx, "fake", "another-public-id-000000", hook(""), hookBody(id, gateway.Paid, 0)); !errors.Is(err, payments.ErrNotFound) {
		t.Fatal(err)
	}
	if payment(t, b, p.ID).State != payments.Open || b.Times(o) != 0 {
		t.Fatal("a call settled a payment")
	}
}

func TestASignedWordWhereTheProviderAnswersNothing(t *testing.T) {
	f := newFake("mute")
	f.info.WebhookOnly = true
	f.say(gateway.Verdict{Unasked: true})
	_, b := onlineBot(t, f)
	hookFor := func(n int, sig string, toman int64) (payments.Payment, plain.Order) {
		o := b.Order(int64(n), 5000)
		p := open(t, b, o, "mute").Payment
		if err := b.Webhook(ctx, "mute", publicID(t, b, "mute"), hook(sig), hookBody(f.opens[len(f.opens)-1].ID, gateway.Paid, toman)); err != nil {
			t.Fatal(err)
		}
		return payment(t, b, p.ID), o
	}
	if p, o := hookFor(1, "secret-key", 5000); p.State != payments.Paid || b.Times(o) != 1 {
		t.Fatal(p.State)
	}
	if p, o := hookFor(2, "secret-key", 100); p.State != payments.Held || p.HeldReason != payments.HeldAmount || b.Times(o) != 0 {
		t.Fatalf("%+v", p)
	}
	if p, o := hookFor(3, "", 5000); p.State != payments.Open || b.Times(o) != 0 {
		t.Fatal("unsigned", p.State)
	}
}

func TestAHeldAnswerDeliversNothingAndTellsTheOwner(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	o := b.Order(1, 5000)
	p := open(t, b, o, "fake").Payment
	f.say(gateway.Verdict{State: gateway.Held, Reason: "pay.held.amount"})
	got, err := b.Check(ctx, p.ID)
	if err != nil || got.State != payments.Held || b.Times(o) != 0 || len(b.HeldList) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	// no second page for it
	again, err := b.Open(ctx, o.Ref(), 1, "fake")
	if err != nil {
		t.Fatal(err)
	}
	if opens, _ := f.counts(); opens != 1 || again.URL != "" || again.Payment.State != payments.Held {
		t.Fatalf("a second page for a held payment: %d %+v", opens, again)
	}
}

func TestAnotherKeyNeverSettlesAnOldPayment(t *testing.T) {
	for _, change := range []map[string]string{{"key": "new-key"}, {"sandbox": "1"}} {
		f := newFake("fake")
		_, b := onlineBot(t, f)
		o := b.Order(1, 5000)
		p := open(t, b, o, "fake").Payment
		b.Save(payments.MethodInput{Kind: "fake", Values: change})
		f.say(paidVerdict())
		got, err := b.Check(ctx, p.ID)
		if err != nil || got.State != payments.Held || got.HeldReason != payments.HeldCredentials || b.Times(o) != 0 {
			t.Fatalf("%v: %+v %v", change, got, err)
		}
	}
}

func TestATestPageOnALiveMethodIsNotSettled(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	b.Save(payments.MethodInput{Kind: "fake", Values: map[string]string{"sandbox": "1"}})
	o := b.Order(1, 5000)
	p := open(t, b, o, "fake").Payment
	if !p.Test {
		t.Fatal("not marked as test")
	}
	b.Save(payments.MethodInput{Kind: "fake", Values: map[string]string{"sandbox": "0"}})
	f.say(paidVerdict())
	if got, _ := b.Check(ctx, p.ID); got.State != payments.Held || b.Times(o) != 0 {
		t.Fatal(got.State)
	}
}

func TestOneTransactionPaysOnePayment(t *testing.T) {
	f := newFake("fake")
	f.say(gateway.Verdict{State: gateway.Paid, Reference: "same-tx"})
	_, b := onlineBot(t, f)
	o1, o2 := b.Order(1, 5000), b.Order(2, 5000)
	p1, p2 := open(t, b, o1, "fake").Payment, open(t, b, o2, "fake").Payment
	together(2, func(i int) { _, _ = b.Check(ctx, []int64{p1.ID, p2.ID}[i]) })
	a, c := payment(t, b, p1.ID), payment(t, b, p2.ID)
	if b.Times(o1)+b.Times(o2) != 1 || (a.State == payments.Paid) == (c.State == payments.Paid) {
		t.Fatalf("%s %s", a.State, c.State)
	}
}

func TestTheScheduleAsksAndEnds(t *testing.T) {
	f := newFake("fake")
	f.info.MoneyBack = 10 * time.Minute
	_, b := onlineBot(t, f)
	o := b.Order(1, 5000)
	p := open(t, b, o, "fake").Payment
	ticks := func(d, step time.Duration) int {
		_, before := f.counts()
		for range int(d / step) {
			b.Clock.Add(step)
			together(2, func(int) { b.Tick(ctx) }) // two processes
		}
		_, after := f.counts()
		return after - before
	}
	// every three minutes until ten past the page's end, then every fifteen
	if n := ticks(30*time.Minute, time.Minute); n != 10 {
		t.Fatalf("fast asks %d", n)
	}
	if n := ticks(3*time.Hour, time.Minute); n < 6 || n > 9 {
		t.Fatalf("slow asks %d", n)
	}
	if got := payment(t, b, p.ID); got.State != payments.Failed {
		t.Fatal(got.State)
	}
	// money that arrives late still pays
	f.say(paidVerdict())
	if got, err := b.Check(ctx, p.ID); err != nil || got.State != payments.Paid || !got.Lapsed || b.Times(o) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestMoneyInOrNoAnswerIsNeverDropped(t *testing.T) {
	for name, c := range map[string]struct {
		v     gateway.Verdict
		after time.Duration
		why   string
	}{
		"money in":  {gateway.Verdict{State: gateway.Waiting, MoneyIn: true}, 49 * time.Hour, payments.HeldPartial},
		"no answer": {gateway.Verdict{}, 3 * time.Hour, payments.HeldSilent},
	} {
		f := newFake("fake")
		_, b := onlineBot(t, f)
		p := open(t, b, b.Order(1, 5000), "fake").Payment
		f.say(c.v)
		b.Clock.Add(5 * time.Minute)
		b.Tick(ctx)
		if got := payment(t, b, p.ID); got.State != payments.Open {
			t.Fatal(name, got.State)
		}
		b.Clock.Add(c.after)
		b.Tick(ctx)
		if got := payment(t, b, p.ID); got.State != payments.Held || got.HeldReason != c.why {
			t.Fatal(name, got.State, got.HeldReason)
		}
	}
}

func TestARefusedPageLeavesNothingOpen(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	f.openErr = &gateway.Refused{Code: "-9"}
	o := b.Order(1, 5000)
	if _, err := b.Open(ctx, o.Ref(), 1, "fake"); !errors.Is(err, payments.ErrGateway) {
		t.Fatal(err)
	}
	list, err := b.Payments(ctx, payments.Filter{})
	if err != nil || len(list) != 1 || list[0].State != payments.Failed {
		t.Fatalf("%+v %v", list, err)
	}
}

func TestDollarsAreAskedRoundedUp(t *testing.T) {
	f := newFake("fake")
	f.info.Currency = "USD"
	_, b := onlineBot(t, f)
	o := b.Order(1, 100_000)
	if _, err := b.Open(ctx, o.Ref(), 1, "fake"); !errors.Is(err, payments.ErrNotOffered) {
		t.Fatalf("no rate: %v", err)
	}
	b.Save(payments.MethodInput{Kind: "fake", Values: map[string]string{"usd_rate": "90000"}})
	open(t, b, o, "fake")
	if f.opens[0].Amount != "1.12" || f.opens[0].Toman != 100_000 {
		t.Fatalf("%+v", f.opens[0])
	}
}
