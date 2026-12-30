package payments_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/drivers"
)

func TestOnlyProvidersWithATestSaySo(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{Drivers: drivers.All()})
	var can []string
	for _, k := range b.Kinds() {
		if k.CanTest {
			can = append(can, k.Kind)
		}
	}
	slices.Sort(can)
	if !slices.Equal(can, []string{"aban", "rikhtam"}) {
		t.Fatal(can)
	}
}

func TestAMethodOfADroppedKindIsShownAndNeverOffered(t *testing.T) {
	f := newFake("gone")
	db, b := onlineBot(t, f)
	p := open(t, b, b.Order(1, 5000), "gone").Payment
	later := db.Bot("i1", paytest.Opts{Clock: b.Clock}) // a version without the driver
	later.On(payments.FeatureOnline)
	list, err := later.Methods(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if ready, reason, err := later.Ready(ctx, list[0]); ready || err != nil || reason != payments.ReasonUnknown {
		t.Fatal(ready, reason, err)
	}
	if c, _, err := later.Choices(ctx, later.Order(2, 5000).Ref(), 2); err != nil || len(c) != 0 {
		t.Fatal(c, err)
	}
	later.Clock.Add(5 * time.Hour)
	later.Tick(ctx) // its open payment is neither a crash nor a quiet failure
	if got := payment(t, b, p.ID); got.State != payments.Held {
		t.Fatal(got.State)
	}
}

func TestASilentGatewayNeverEndsAsFailed(t *testing.T) {
	for name, set := range map[string]func(*fake){
		"webhook only": func(f *fake) { f.info.WebhookOnly = true },
		"unasked":      func(f *fake) { f.say(gateway.Verdict{State: gateway.Waiting, Unasked: true}) },
	} {
		f := newFake("fake")
		set(f)
		_, b := onlineBot(t, f)
		o := b.Order(1, 5000)
		p := open(t, b, o, "fake").Payment
		b.Clock.Add(3 * time.Hour)
		b.Tick(ctx)
		got := payment(t, b, p.ID)
		if got.State != payments.Held || got.HeldReason != payments.HeldSilent || len(b.HeldList) != 1 {
			t.Fatal(name, got.State, got.HeldReason)
		}
		// the owner looked and settles it by hand
		if _, _, err := b.Approve(ctx, p.ID, admin); err != nil || b.Times(o) != 1 {
			t.Fatal(name, err)
		}
	}
}

func TestASignedPaidNeedsOurAmountAndReference(t *testing.T) {
	f := newFake("mute")
	f.info.WebhookOnly = true
	f.fee = 150
	_, b := onlineBot(t, f)
	for n, c := range []struct {
		ref   string // "" means ours
		toman int64
		want  string
	}{{"", 5000, ""}, {"someone-elses", 5000, payments.HeldOrder}, {"", 5150, payments.HeldAmount}} {
		o := b.Order(int64(n+1), 5000)
		p := open(t, b, o, "mute").Payment
		id := f.order(n + 1)
		ref := c.ref
		if ref == "" {
			ref = "ref-" + id
		}
		body := fmt.Appendf(nil, `{"order":%q,"ref":%q,"state":%d,"toman":%d}`, id, ref, gateway.Paid, c.toman)
		if err := b.Webhook(ctx, "mute", publicID(t, b, "mute"), hook("secret-key"), body); err != nil {
			t.Fatal(err)
		}
		got := payment(t, b, p.ID)
		if got.Asked != 5150 || got.HeldReason != c.want || (c.want == "") != (got.State == payments.Paid) {
			t.Fatal(n, got.State, got.HeldReason, got.Asked)
		}
		// a fee on top still settles the order's own price, nothing else
		if c.want == "" && (b.Times(o) != 1 || got.Price != 5000 || b.Balance(o.User) != 0) {
			t.Fatal("price", got.Price, b.Balance(o.User))
		}
	}
}

func TestARefusedSetupIsUnknownAndToldOnce(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	p := open(t, b, b.Order(1, 5000), "fake").Payment
	f.checkErr = &gateway.Refused{Code: "401", Msg: "wrong key", Setup: true}
	for range 3 {
		if got, err := b.Check(ctx, p.ID); err != nil || got.State != payments.Open {
			t.Fatal(got.State, err)
		}
	}
	if len(b.Setups) != 1 {
		t.Fatal(b.Setups)
	}
	if m, _ := b.Method(ctx, "fake"); m.Problem != "wrong key" {
		t.Fatal(m.Problem)
	}
	f.checkErr = nil
	if _, err := b.Check(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if m, _ := b.Method(ctx, "fake"); m.Problem != "" {
		t.Fatal(m.Problem)
	}
}

func TestNamedIdsAreBounded(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	open(t, b, b.Order(1, 5000), "fake")
	for i := range 8 {
		body := fmt.Appendf(nil, `{"order":%q,"ref":"n%d"}`, f.order(1), i)
		if err := b.Webhook(ctx, "fake", publicID(t, b, "fake"), hook(""), body); err != nil {
			t.Fatal(err)
		}
	}
	last := f.checks[len(f.checks)-1].Named
	if len(last) != 5 || last[0] != "n7" {
		t.Fatal(last)
	}
}
