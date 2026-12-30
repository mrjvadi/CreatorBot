package payments_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/bankfeed"
)

func smsBot(t *testing.T) (paytest.DB, *paytest.Bot, payments.Method) {
	t.Helper()
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.On(payments.FeatureSMS)
	b.Save(payments.MethodInput{Kind: payments.KindCard,
		Values: map[string]string{payments.FieldSMS: "1", payments.FieldForAppKey: "fk", payments.FieldRikhtamKey: "rk"}})
	b.Card(luhnCard("603799123456789"), 0)
	m, err := b.Method(ctx, payments.KindCard)
	if err != nil {
		t.Fatal(err)
	}
	return db, b, m
}

func sms(b *paytest.Bot, id string, toman int64) bankfeed.Deposit {
	return bankfeed.Deposit{Source: bankfeed.ForApp, ExternalID: id, AmountRial: toman * 10, Recognised: true,
		ReceivedAt: b.Clock.Now(), Bank: "b"}
}

func TestEveryOpenCardPaymentAsksItsOwnSum(t *testing.T) {
	_, b, _ := smsBot(t)
	seen := map[int64]bool{}
	together(30, func(i int) {
		o := b.Order(int64(i+1), 10_000)
		out, err := b.Open(ctx, o.Ref(), o.User, payments.KindCard)
		if err != nil {
			t.Error(err)
			return
		}
		if !out.SMS || out.Payment.Asked <= 10_000 || out.Payment.Asked > 10_999 {
			t.Error("asked", out.Payment.Asked)
		}
	})
	list, _ := b.Payments(ctx, payments.Filter{Limit: 100})
	for _, p := range list {
		if seen[p.Asked] {
			t.Fatalf("sum %d asked twice", p.Asked)
		}
		seen[p.Asked] = true
	}
	if len(seen) != 30 {
		t.Fatal(len(seen))
	}
}

func TestTheBanksSMSPaysOnce(t *testing.T) {
	_, b, m := smsBot(t)
	o := b.Order(1, 10_000)
	p := open(t, b, o, payments.KindCard).Payment
	together(6, func(i int) {
		if _, err := b.TakeDeposit(ctx, m, sms(b, "one", p.Asked)); err != nil {
			t.Error(err)
		}
	})
	if b.Times(o) != 1 || payment(t, b, p.ID).State != payments.Paid {
		t.Fatalf("delivered %d", b.Times(o))
	}
	// the same transfer told by the other source, and a replay with a new id
	for i, src := range []string{bankfeed.Rikhtam, bankfeed.ForApp} {
		d := sms(b, fmt.Sprint("again", i), p.Asked)
		d.Source = src
		got, err := b.TakeDeposit(ctx, m, d)
		if err != nil || got.Status != payments.DepositUnmatched {
			t.Fatalf("%+v %v", got, err)
		}
	}
	// and the paid sum is not asked again for three days
	p2 := open(t, b, b.Order(2, 10_000), payments.KindCard).Payment
	if p2.Asked == p.Asked {
		t.Fatal("sum reused")
	}
}

func TestAnSMSNeverGuesses(t *testing.T) {
	db, b, m := smsBot(t)
	o := b.Order(1, 10_000)
	p := open(t, b, o, payments.KindCard).Payment
	check := func(name string, d bankfeed.Deposit, status, note string) {
		t.Helper()
		got, err := b.TakeDeposit(ctx, m, d)
		if err != nil || got.Status != status || got.Note != note {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	check("wrong sum", sms(b, "a", p.Asked+1), payments.DepositUnmatched, payments.NoteNone)
	odd := sms(b, "b", p.Asked)
	odd.AmountRial++
	check("odd rial", odd, payments.DepositIgnored, payments.NoteUnrecognised)
	doubt := sms(b, "c", p.Asked)
	doubt.Recognised = false
	check("not recognised", doubt, payments.DepositIgnored, payments.NoteUnrecognised)
	old := sms(b, "d", p.Asked)
	old.ReceivedAt = b.Clock.Now().Add(-73 * time.Hour)
	check("too old", old, payments.DepositIgnored, payments.NoteOld)
	before := sms(b, "e", p.Asked)
	before.ReceivedAt = b.Clock.Now().Add(-time.Hour)
	check("older than the payment", before, payments.DepositUnmatched, payments.NoteNone)
	if err := b.SetAccess(ctx, payments.KindCard, 1, payments.Block, "", admin); err != nil {
		t.Fatal(err)
	}
	check("blocked", sms(b, "f", p.Asked), payments.DepositUnmatched, payments.NoteBlocked)
	if b.Times(o) != 0 {
		t.Fatal("paid")
	}
	if len(b.Unmatched) == 0 {
		t.Fatal("nobody told")
	}
	other := db.Bot("i2", paytest.Opts{})
	if _, err := other.DepositKey(ctx, m.PublicID, bankfeed.ForApp, "fk"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatal("another instance", err)
	}
	for _, k := range []string{"", "rk", "fk "} {
		if _, err := b.DepositKey(ctx, m.PublicID, bankfeed.ForApp, k); !errors.Is(err, payments.ErrNotFound) {
			t.Fatal("key", k, err)
		}
	}
	if _, err := b.DepositKey(ctx, m.PublicID, bankfeed.ForApp, "fk"); err != nil {
		t.Fatal(err)
	}
}

func TestTheOwnerAttachesADepositOnce(t *testing.T) {
	_, b, m := smsBot(t)
	o1, o2 := b.Order(1, 10_000), b.Order(2, 10_000)
	p1, p2 := open(t, b, o1, payments.KindCard).Payment, open(t, b, o2, payments.KindCard).Payment
	d, err := b.TakeDeposit(ctx, m, sms(b, "x", 10_000)) // the payer rounded down
	if err != nil || d.Status != payments.DepositUnmatched {
		t.Fatal(d, err)
	}
	small, _ := b.TakeDeposit(ctx, m, sms(b, "y", 9_000))
	if _, err := b.Attach(ctx, small.ID, p1.ID, admin); !errors.Is(err, payments.ErrInvalid) {
		t.Fatal("too small", err)
	}
	together(4, func(i int) { _, _ = b.Attach(ctx, d.ID, []int64{p1.ID, p2.ID}[i%2], admin) })
	if b.Times(o1)+b.Times(o2) != 1 {
		t.Fatalf("delivered %d and %d", b.Times(o1), b.Times(o2))
	}
}

func TestOldSMSAreDropped(t *testing.T) {
	_, b, m := smsBot(t)
	if _, err := b.TakeDeposit(ctx, m, sms(b, "z", 1)); err != nil {
		t.Fatal(err)
	}
	b.Clock.Add(91 * 24 * time.Hour)
	b.Tick(ctx)
	if d, err := b.Deposits(ctx, "", 0); err != nil || len(d) != 0 {
		t.Fatal(d, err)
	}
}
