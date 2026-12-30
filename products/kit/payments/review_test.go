package payments_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/plain"
)

func TestAutoApprove(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.Save(payments.MethodInput{Kind: payments.KindCard, AutoApproveMinutes: 30})
	b.Card(luhnCard("603799123456789"), 0)
	offO := b.Order(1, 1000)
	off := receipt(t, b, open(t, b, offO, payments.KindCard).Payment, "off")
	b.Clock.Add(time.Hour)
	b.Tick(ctx)
	if got, _ := b.Payment(ctx, off.ID); got.State != payments.Review {
		t.Fatalf("approved with the switch off: %s", got.State)
	}
	b.On(payments.FeatureAuto)
	blocked, closed, fine := b.Order(2, 1000), b.Order(3, 1000), b.Order(4, 1000)
	ps := map[int64]payments.Payment{}
	for _, o := range []plain.Order{blocked, closed, fine} {
		ps[o.ID] = receipt(t, b, open(t, b, o, payments.KindCard).Payment, "auto"+o.Ref())
	}
	if err := b.SetAccess(ctx, payments.KindCard, 2, payments.Block, "", admin); err != nil {
		t.Fatal(err)
	}
	if err := b.Orders.Cancel(ctx, closed.Ref()); err != nil {
		t.Fatal(err)
	}
	b.Tick(ctx)
	if got, _ := b.Payment(ctx, ps[fine.ID].ID); got.State != payments.Review {
		t.Fatal("approved before its time")
	}
	b.Clock.Add(31 * time.Minute)
	together(3, func(int) { b.Tick(ctx) })
	for o, want := range map[int64]payments.State{blocked.ID: payments.Review, closed.ID: payments.Review, fine.ID: payments.Paid} {
		if got, _ := b.Payment(ctx, ps[o].ID); got.State != want {
			t.Errorf("order %d: %s, want %s", o, got.State, want)
		}
	}
	if b.Times(fine) != 1 {
		t.Fatalf("delivered %d", b.Times(fine))
	}
	// a picture any payment has carried before is never approved by itself
	p := ps[closed.ID]
	if _, _, err := b.Reject(ctx, p.ID, admin); err != nil {
		t.Fatal(err)
	}
	again := b.Order(5, 1000)
	q := receipt(t, b, open(t, b, again, payments.KindCard).Payment, "auto"+closed.Ref())
	b.Clock.Add(time.Hour)
	b.Tick(ctx)
	if got, _ := b.Payment(ctx, q.ID); got.State != payments.Review {
		t.Fatalf("a used picture approved itself: %s", got.State)
	}
}

func TestMethodsAreOfferedOnlyToThoseTheyAreFor(t *testing.T) {
	_, b := cardBot(t)
	m, _ := b.Method(ctx, payments.KindCard)
	b.Save(payments.MethodInput{Kind: payments.KindCard, Min: 1000, Max: 5000, Version: m.Version})
	offered := func(amount, user int64) bool {
		c, _, err := b.Choices(ctx, b.Order(user, amount).Ref(), user)
		if err != nil {
			t.Fatal(err)
		}
		return len(c) == 1
	}
	if offered(999, 1) || !offered(1000, 1) || !offered(5000, 1) || offered(5001, 1) {
		t.Error("limits")
	}
	if err := b.SetAccess(ctx, payments.KindCard, 7, payments.Allow, "", admin); err != nil {
		t.Fatal(err)
	}
	if offered(2000, 1) || !offered(2000, 7) {
		t.Error("allow list")
	}
	if err := b.SetAccess(ctx, payments.KindCard, 7, payments.Block, "", admin); err != nil {
		t.Fatal(err)
	}
	if offered(2000, 7) {
		t.Error("blocked")
	}
}

func TestSchema(t *testing.T) {
	db := paytest.New(t)
	payments.AssertSchema(t, db.OwnerDSN)
}
