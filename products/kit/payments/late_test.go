package payments_test

import (
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/gateway"
)

// A call the edge server kept may come days late, when the payment is closed
// and the gateway may not answer at that moment. It must still be followed up.
func TestALateCallOnAClosedPaymentIsNotLost(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	o := b.Order(1, 5000)
	p := open(t, b, o, "fake").Payment
	b.Clock.Add(4 * time.Hour)
	b.Tick(ctx)
	if got := payment(t, b, p.ID); got.State != payments.Failed {
		t.Fatal(got.State)
	}
	b.Clock.Add(60 * time.Hour)
	f.mu.Lock()
	f.checkErr = gateway.ErrUnavailable
	f.mu.Unlock()
	body := hookBody(f.order(1), gateway.Paid, 5000)
	if err := b.Webhook(ctx, "fake", publicID(t, b, "fake"), hook(""), body); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.checkErr, f.verdict = nil, paidVerdict()
	f.mu.Unlock()
	b.Clock.Add(5 * time.Minute)
	b.Tick(ctx)
	got := payment(t, b, p.ID)
	if got.State != payments.Paid || !got.Lapsed || b.Times(o) != 1 {
		t.Fatalf("%+v", got)
	}
	// the same call again changes nothing
	if err := b.Webhook(ctx, "fake", publicID(t, b, "fake"), hook(""), body); err != nil {
		t.Fatal(err)
	}
	if b.Times(o) != 1 {
		t.Fatal("delivered twice")
	}
}

func TestAClosedPaymentStopsBeingAsked(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	p := open(t, b, b.Order(1, 5000), "fake").Payment
	f.say(gateway.Verdict{State: gateway.Closed})
	b.Clock.Add(5 * time.Minute)
	b.Tick(ctx)
	f.say(gateway.Verdict{})
	if _, err := b.Return(ctx, f.token(1), nil); err != nil {
		t.Fatal(err)
	}
	for range 100 { // a silent gateway is asked for two hours, then left
		b.Clock.Add(3 * time.Minute)
		b.Tick(ctx)
	}
	_, before := f.counts()
	b.Clock.Add(time.Hour)
	b.Tick(ctx)
	if _, after := f.counts(); after != before || before < 10 || before > 50 {
		t.Fatal(before, after)
	}
	if got := payment(t, b, p.ID); got.State != payments.Failed {
		t.Fatal(got.State)
	}
}

func TestANoticeDuringAnAskIsSentAgain(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	p := open(t, b, b.Order(1, 5000), "fake").Payment
	f.mu.Lock()
	f.delay = 500 * time.Millisecond
	f.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = b.Check(ctx, p.ID)
	}()
	time.Sleep(100 * time.Millisecond)
	err := b.Webhook(ctx, "fake", publicID(t, b, "fake"), hook(""), hookBody(f.order(1), gateway.Paid, 5000))
	<-done
	if !errors.Is(err, payments.ErrBusy) {
		t.Fatal(err)
	}
}

func TestAnSMSThatWaitedAtTheEdge(t *testing.T) {
	_, b, m := smsBot(t)
	o := b.Order(1, 10_000)
	p := open(t, b, o, payments.KindCard).Payment
	d := sms(b, "late", p.Asked)
	b.Clock.Add(73 * time.Hour)
	arrived := b.Clock.Now().Add(-71 * time.Hour)
	stale := d
	stale.ExternalID = "no-hint"
	if got, err := b.TakeDeposit(ctx, m, stale); err != nil || got.Status != payments.DepositIgnored {
		t.Fatalf("%+v %v", got, err)
	}
	if len(b.Unmatched) != 1 {
		t.Fatal("the owner was not told")
	}
	d.Arrived = arrived
	if got, err := b.TakeDeposit(ctx, m, d); err != nil || got.Status != payments.DepositMatched {
		t.Fatalf("%+v %v", got, err)
	}
	if b.Times(o) != 1 {
		t.Fatal(b.Times(o))
	}
}
