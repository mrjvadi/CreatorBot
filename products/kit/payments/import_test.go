package payments_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
)

func earlier(id int64, state payments.State) payments.Imported {
	return payments.Imported{Payment: payments.Payment{ID: id, Order: "plan|1||0", User: 7, Kind: payments.KindCard, State: state,
		Price: 5000, Currency: "IRT", Asked: 5000, AskedCurrency: "IRT", Title: "Monthly", CreatedAt: time.Now()}}
}

func TestImportFollowsTheOldRowOnlyWhereItMovedOn(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	take := func(list ...payments.Imported) {
		t.Helper()
		if skipped, err := b.Import(ctx, list); err != nil || skipped != 0 {
			t.Fatal(skipped, err)
		}
	}
	take(earlier(1, payments.Paid), earlier(2, payments.Open), earlier(3, payments.Open), earlier(4, payments.Open))
	take(earlier(1, payments.Paid), earlier(2, payments.Review), earlier(3, payments.Rejected), earlier(4, payments.Failed))
	for id, want := range map[int64]payments.State{1: payments.Paid, 2: payments.Review, 3: payments.Rejected, 4: payments.Failed} {
		if got := payment(t, b, id).State; got != want {
			t.Fatal(id, got, want)
		}
	}
	// an old row that lags behind changes nothing
	take(earlier(1, payments.Open), earlier(3, payments.Open))
	if payment(t, b, 1).State != payments.Paid || payment(t, b, 3).State != payments.Rejected {
		t.Fatal("an older word moved a decided payment")
	}
}

func TestImportSkipsARowTheRulesRefuse(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	bad := earlier(1, payments.Open)
	bad.Payment.Currency = "irt"
	skipped, err := b.Import(ctx, []payments.Imported{bad, earlier(2, payments.Open)})
	if err != nil || skipped != 1 || payment(t, b, 2).State != payments.Open {
		t.Fatal(skipped, err)
	}
}

// A page an earlier version opened and gave up on is still asked about while it
// can be paid.
func TestImportAsksAboutAPageThatCanStillBePaid(t *testing.T) {
	f := newFake("fake")
	_, b := onlineBot(t, f)
	gaveUp := func(id int64, until time.Duration) payments.Imported {
		in := earlier(id, payments.Failed)
		in.Payment.Kind, in.ProviderRef, in.PageUntil = "fake", "ref", b.Clock.Now().Add(until)
		return in
	}
	if _, err := b.Import(ctx, []payments.Imported{gaveUp(1, time.Hour), gaveUp(2, -time.Hour)}); err != nil {
		t.Fatal(err)
	}
	b.Tick(ctx)
	if _, checks := f.counts(); checks != 1 {
		t.Fatal("asked", checks)
	}
}
