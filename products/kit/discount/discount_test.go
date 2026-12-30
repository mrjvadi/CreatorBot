package discount_test

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/discount"
	"github.com/mrjvadi/products/kit/internal/shoptest"
	"github.com/mrjvadi/products/kit/pgstore"
)

func TestWhatACodeTakesOff(t *testing.T) {
	cases := []struct {
		name      string
		base      int64
		d         discount.Discount
		pay, gave int64
	}{
		{"no discount", 1000, discount.Discount{}, 1000, 0},
		{"percent", 1000, discount.Discount{Percent: 10}, 900, 100},
		{"percent rounds the discount down", 999, discount.Discount{Percent: 10}, 900, 99},
		{"one percent of 99 is nothing", 99, discount.Discount{Percent: 1}, 99, 0},
		{"the whole price", 1000, discount.Discount{Percent: 100}, 0, 1000},
		{"more than the whole percent", 1000, discount.Discount{Percent: 300}, 0, 1000},
		{"amount", 1000, discount.Discount{Amount: 300}, 700, 300},
		{"amount above the price", 1000, discount.Discount{Amount: 5000}, 0, 1000},
		{"negative amount takes nothing", 1000, discount.Discount{Amount: -5}, 1000, 0},
		{"free stays free", 0, discount.Discount{Percent: 50}, 0, 0},
		{"negative base is zero", -10, discount.Discount{}, 0, 0},
		{"huge base does not overflow", math.MaxInt64, discount.Discount{Percent: 50}, math.MaxInt64 - math.MaxInt64/2, math.MaxInt64 / 2},
	}
	for _, c := range cases {
		if pay, off := c.d.Apply(c.base); pay != c.pay || off != c.gave {
			t.Errorf("%s: pay %d off %d, want %d %d", c.name, pay, off, c.pay, c.gave)
		}
	}
}

func TestACodeThatWouldMeanNothingIsRefused(t *testing.T) {
	for _, d := range []discount.Discount{
		{Code: "x"}, {Code: "BOTH", Percent: 10, Amount: 5, Currency: "IRT"}, {Code: "NONE"},
		{Code: "BIG", Percent: 101}, {Code: "NOCUR", Amount: 5}, {Code: "NEG", Percent: 5, MaxUses: -1},
	} {
		if err := d.Check(); !errors.Is(err, pgstore.ErrInvalid) {
			t.Errorf("%+v: %v", d, err)
		}
	}
	if discount.NormalizeCode(" now۱۰ ") != "NOW10" {
		t.Error("persian digits and case")
	}
}

type shop struct {
	*discount.Codes
	tx func(context.Context, func(pgx.Tx) error) error
}

func open(t *testing.T) (func(string) shop, context.Context) {
	connect := shoptest.New(t)
	return func(instance string) shop {
		pool := connect(instance)
		return shop{
			Codes: discount.New(discount.Config{DB: pool, Instance: shoptest.Instance}),
			tx:    func(ctx context.Context, f func(pgx.Tx) error) error { return shoptest.Tx(ctx, pool, f) },
		}
	}, context.Background()
}

func (s shop) order(ctx context.Context, order, user int64, code string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		q, err := s.Lock(ctx, tx, discount.Ref{Code: code}, discount.Order{User: user, Base: 1000, Currency: "IRT"}, time.Now())
		if err != nil {
			return err
		}
		return s.Use(ctx, tx, order, q.ID, user)
	})
}

func (s shop) code(t *testing.T, d discount.Discount) discount.Discount {
	t.Helper()
	d.Enabled = true
	out, err := s.SaveDiscount(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func race(n int, f func(i int) error) (ok int) {
	var wg sync.WaitGroup
	var done atomic.Int64
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if f(i) == nil {
				done.Add(1)
			}
		}()
	}
	wg.Wait()
	return int(done.Load())
}

func TestRacingOrdersNeverUseACodeMoreThanAllowed(t *testing.T) {
	connect, ctx := open(t)
	s := connect("inst_A")
	s.code(t, discount.Discount{Code: "THREE", Percent: 10, MaxUses: 3, PerUser: 0})
	if got := race(20, func(i int) error { return s.order(ctx, int64(i+1), int64(100+i), "three") }); got != 3 {
		t.Fatalf("%d orders got a code with 3 uses", got)
	}
	s.code(t, discount.Discount{Code: "ONCE", Percent: 10, PerUser: 1})
	if got := race(20, func(i int) error { return s.order(ctx, int64(100+i), 7, "ONCE") }); got != 1 {
		t.Fatalf("one person used a once-each code %d times", got)
	}
}

func TestAReleasedUseCanBeTakenAgain(t *testing.T) {
	connect, ctx := open(t)
	s := connect("inst_A")
	d := s.code(t, discount.Discount{Code: "ONE", Percent: 10, MaxUses: 1})
	if err := s.order(ctx, 1, 7, "ONE"); err != nil {
		t.Fatal(err)
	}
	if err := s.order(ctx, 2, 8, "ONE"); !errors.Is(err, discount.ErrUsedUp) {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.tx(ctx, func(tx pgx.Tx) error { return s.Release(ctx, tx, 1) }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.order(ctx, 2, 8, "ONE"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDiscount(ctx, d.ID); !errors.Is(err, pgstore.ErrConflict) {
		t.Fatalf("a used code was deleted: %v", err)
	}
}

func TestGuessingStopsAfterTheLimitEvenInParallel(t *testing.T) {
	connect, ctx := open(t)
	s := connect("inst_A")
	var looked atomic.Int64
	race(20, func(int) error {
		return s.Try(ctx, 7, time.Now(), func() error { looked.Add(1); return discount.ErrUnknown })
	})
	if looked.Load() != discount.MaxTries {
		t.Fatalf("%d guesses were looked at", looked.Load())
	}
	if err := s.Try(ctx, 8, time.Now(), func() error { return nil }); err != nil {
		t.Fatal("another customer is blocked:", err)
	}
	if err := s.Try(ctx, 7, time.Now().Add(discount.TryWindow+time.Second), func() error { return nil }); err != nil {
		t.Fatal("still blocked after the window:", err)
	}
}

func TestOneShopNeverSeesAnothersCodesOrSelections(t *testing.T) {
	connect, ctx := open(t)
	a, b := connect("inst_A"), connect("inst_B")
	d := a.code(t, discount.Discount{Code: "MINE", Percent: 10})
	if err := a.Select(ctx, 7, "p:1", d.ID); err != nil {
		t.Fatal(err)
	}
	if id, err := a.Selected(ctx, 7, "p:1"); err != nil || id != d.ID {
		t.Fatal(id, err)
	}
	if id, _ := b.Selected(ctx, 7, "p:1"); id != 0 {
		t.Fatal("selection leaked")
	}
	if list, err := b.Discounts(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if err := b.order(ctx, 1, 7, "MINE"); !errors.Is(err, discount.ErrUnknown) {
		t.Fatal(err)
	}
	if err := b.DeleteDiscount(ctx, d.ID); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestASwitchedOffShopTakesNoNewUse(t *testing.T) {
	connect, ctx := shoptest.New(t), context.Background()
	pool := connect("inst_A")
	codes := discount.New(discount.Config{DB: pool, Instance: shoptest.Instance, Switch: "codes_on", DefaultOn: true})
	s := shop{Codes: codes, tx: func(ctx context.Context, f func(pgx.Tx) error) error { return shoptest.Tx(ctx, pool, f) }}
	s.code(t, discount.Discount{Code: "SWITCH", Percent: 10, PerUser: 0})
	if err := s.order(ctx, 1, 7, "SWITCH"); err != nil {
		t.Fatalf("on by default: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into settings (key, value) values ('codes_on', '0')`); err != nil {
		t.Fatal(err)
	}
	if err := s.order(ctx, 2, 8, "SWITCH"); !discount.IsRefusal(err) {
		t.Fatalf("switched off: %v", err)
	}
	if ok, err := s.HasLiveDiscount(ctx, time.Now()); err != nil || ok {
		t.Fatalf("switched off, still offered: %v %v", ok, err)
	}
	if list, err := s.Discounts(ctx); err != nil || len(list) != 1 || list[0].Used != 1 {
		t.Fatalf("the use already held stays: %+v %v", list, err)
	}
}
