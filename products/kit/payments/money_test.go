package payments_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/plain"
	"github.com/mrjvadi/products/kit/wallet"
)

const (
	cardA = "6037991234567893"
	cardB = "6219861000000003"
	admin = int64(900)
)

var ctx = context.Background()

func luhnCard(prefix string) string {
	for d := range 10 {
		n := prefix + string(rune('0'+d))
		if _, err := cardParse(n); err == nil {
			return n
		}
	}
	panic("no check digit")
}

func cardBot(t *testing.T) (paytest.DB, *paytest.Bot) {
	t.Helper()
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.Card(luhnCard("603799123456789"), 0)
	return db, b
}

func open(t *testing.T, b *paytest.Bot, o plain.Order, kind string) payments.Opening {
	t.Helper()
	out, err := b.Open(ctx, o.Ref(), o.User, kind)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func receipt(t *testing.T, b *paytest.Bot, p payments.Payment, picture string) payments.Payment {
	t.Helper()
	out, err := b.SubmitReceipt(ctx, p.ID, p.User, "file-"+picture, picture, "photo")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func orderStatus(t *testing.T, b *paytest.Bot, o plain.Order) string {
	t.Helper()
	got, err := b.Orders.Order(ctx, o.Ref())
	if err != nil {
		t.Fatal(err)
	}
	return got.Status
}

// together runs f n times at once.
func together(n int, f func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f(i)
		}()
	}
	close(start)
	wg.Wait()
}

func TestASecondPressShowsTheSamePayment(t *testing.T) {
	_, b := cardBot(t)
	o := b.Order(1, 50_000)
	ids := map[int64]bool{}
	var mu sync.Mutex
	together(8, func(int) {
		out, err := b.Open(ctx, o.Ref(), 1, payments.KindCard)
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		ids[out.Payment.ID] = true
		mu.Unlock()
	})
	if len(ids) != 1 {
		t.Fatalf("payments of one order: %d", len(ids))
	}
}

func TestTwoAdminsSettleOnce(t *testing.T) {
	_, b := cardBot(t)
	o := b.Order(1, 50_000)
	p := receipt(t, b, open(t, b, o, payments.KindCard).Payment, "pic1")
	var changed atomic.Int32
	together(8, func(i int) {
		_, ok, err := b.Approve(ctx, p.ID, admin+int64(i))
		if err != nil {
			t.Error(err)
		}
		if ok {
			changed.Add(1)
		}
	})
	if changed.Load() != 1 || b.Times(o) != 1 || orderStatus(t, b, o) != plain.PaidOrder || b.Balance(1) != 0 {
		t.Fatalf("changed %d delivered %d status %s balance %d", changed.Load(), b.Times(o), orderStatus(t, b, o), b.Balance(1))
	}
}

func TestApproveAndRejectAtOnceDecideOnce(t *testing.T) {
	_, b := cardBot(t)
	for i := range 6 {
		o := b.Order(int64(10+i), 50_000)
		p := receipt(t, b, open(t, b, o, payments.KindCard).Payment, "both"+o.Ref())
		var approved, rejected bool
		together(2, func(j int) {
			if j == 0 {
				_, approved, _ = b.Approve(ctx, p.ID, admin)
			} else {
				_, rejected, _ = b.Reject(ctx, p.ID, admin+1)
			}
		})
		if approved == rejected {
			t.Fatalf("approved %v rejected %v", approved, rejected)
		}
		if want := map[bool]int{true: 1, false: 0}[approved]; b.Times(o) != want {
			t.Fatalf("delivered %d, approved %v", b.Times(o), approved)
		}
	}
}

func TestTheSamePictureDoesNotPayTwice(t *testing.T) {
	_, b := cardBot(t)
	o1, o2 := b.Order(1, 50_000), b.Order(2, 50_000)
	p1 := open(t, b, o1, payments.KindCard).Payment
	p2 := open(t, b, o2, payments.KindCard).Payment
	receipt(t, b, p1, "same")
	if _, err := b.SubmitReceipt(ctx, p2.ID, 2, "f", "same", "photo"); !errors.Is(err, payments.ErrDuplicate) {
		t.Fatalf("second use: %v", err)
	}
	if _, _, err := b.Reject(ctx, p1.ID, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SubmitReceipt(ctx, p2.ID, 2, "f", "same", "photo"); err != nil {
		t.Fatalf("a rejected payment frees its picture: %v", err)
	}
}

func TestSomebodyElsesPaymentTakesNoReceipt(t *testing.T) {
	db, b := cardBot(t)
	o := b.Order(1, 50_000)
	p := open(t, b, o, payments.KindCard).Payment
	if _, err := b.SubmitReceipt(ctx, p.ID, 2, "f", "u", "photo"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatalf("another user: %v", err)
	}
	if _, err := b.Open(ctx, o.Ref(), 2, payments.KindCard); !errors.Is(err, payments.ErrClosed) {
		t.Fatalf("another user's order: %v", err)
	}
	other := db.Bot("i2", paytest.Opts{})
	if _, err := other.Payment(ctx, p.ID); !errors.Is(err, payments.ErrNotFound) {
		t.Fatalf("another instance reads it: %v", err)
	}
	if _, _, err := other.Approve(ctx, p.ID, admin); !errors.Is(err, payments.ErrNotFound) {
		t.Fatalf("another instance approves it: %v", err)
	}
	if ms, _ := other.Methods(ctx); len(ms) != 0 {
		t.Fatal("another instance sees the methods")
	}
}

func TestMoneyForAClosedOrderGoesToTheWalletOnce(t *testing.T) {
	_, b := cardBot(t)
	o := b.Order(1, 50_000)
	p := receipt(t, b, open(t, b, o, payments.KindCard).Payment, "late")
	if err := b.Orders.Cancel(ctx, o.Ref()); err != nil {
		t.Fatal(err)
	}
	together(4, func(int) { _, _, _ = b.Approve(ctx, p.ID, admin) })
	got, _ := b.Payment(ctx, p.ID)
	if !got.Late || got.State != payments.Paid || b.Balance(1) != 50_000 {
		t.Fatalf("late %v state %s balance %d", got.Late, got.State, b.Balance(1))
	}
}

func TestProofAfterExpiryReopensAndIsMarked(t *testing.T) {
	_, b := cardBot(t)
	o := b.Order(1, 50_000)
	p := open(t, b, o, payments.KindCard).Payment
	if _, _, err := b.Close(ctx, p.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := receipt(t, b, p, "afterwards"); got.State != payments.Review || !got.Lapsed {
		t.Fatalf("%+v", got)
	}
	// one an admin rejected takes nothing
	o2 := b.Order(2, 50_000)
	p2 := open(t, b, o2, payments.KindCard).Payment
	if _, _, err := b.Reject(ctx, p2.ID, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SubmitReceipt(ctx, p2.ID, 2, "f", "u2", "photo"); !errors.Is(err, payments.ErrState) {
		t.Fatalf("rejected: %v", err)
	}
}

func TestTheWalletPaysOnceAndNeverBelowZero(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.Save(payments.MethodInput{Kind: payments.KindWallet})
	fund := func(user, n int64) {
		tx, err := b.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := wallet.Apply(ctx, tx, wallet.Move{User: user, Currency: "IRT", Delta: n, Reason: wallet.ReasonTopup}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	fund(1, 100)
	o := b.Order(1, 60)
	var paid atomic.Int32
	together(8, func(int) {
		if _, err := b.Open(ctx, o.Ref(), 1, payments.KindWallet); err == nil {
			paid.Add(1)
		} else if !errors.Is(err, payments.ErrClosed) {
			t.Error(err)
		}
	})
	if paid.Load() != 1 || b.Balance(1) != 40 || b.Times(o) != 1 {
		t.Fatalf("paid %d balance %d delivered %d", paid.Load(), b.Balance(1), b.Times(o))
	}
	// two different orders racing for the last of the balance
	o1, o2 := b.Order(1, 40), b.Order(1, 40)
	paid.Store(0)
	together(2, func(i int) {
		o := []plain.Order{o1, o2}[i]
		if _, err := b.Open(ctx, o.Ref(), 1, payments.KindWallet); err == nil {
			paid.Add(1)
		} else if !errors.Is(err, wallet.ErrInsufficient) {
			t.Error(err)
		}
	})
	if paid.Load() != 1 || b.Balance(1) != 0 {
		t.Fatalf("paid %d balance %d", paid.Load(), b.Balance(1))
	}
	// a top-up cannot be paid from the wallet
	top, err := b.Orders.Create(ctx, 1, "charge", 10, "IRT", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Open(ctx, top.Ref(), 1, payments.KindWallet); !errors.Is(err, payments.ErrNotOffered) {
		t.Fatalf("top-up from wallet: %v", err)
	}
}

func TestTheLastRoomOfACardGoesToOne(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.Card(luhnCard("603799123456789"), 100_000)
	var got atomic.Int32
	together(8, func(i int) {
		o := b.Order(int64(i+1), 60_000)
		_, err := b.Open(ctx, o.Ref(), o.User, payments.KindCard)
		switch {
		case err == nil:
			got.Add(1)
		case !errors.Is(err, payments.ErrNotOffered) && !errors.Is(err, payments.ErrNoRoom):
			t.Error(err)
		}
	})
	if got.Load() != 1 {
		t.Fatalf("%d payments took the room", got.Load())
	}
	// an unpaid sum is held only until the deadline, and a new day is empty
	b.Clock.Add(2 * time.Hour)
	open(t, b, b.Order(20, 60_000), payments.KindCard)
}

func TestOneCardForTheLifeOfAPayment(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.Card(luhnCard("603799123456789"), 0)
	b.Card(luhnCard("621986100000000"), 0)
	o := b.Order(1, 5000)
	first := open(t, b, o, payments.KindCard)
	for range 10 {
		b.Clock.Add(time.Minute)
		if again := open(t, b, o, payments.KindCard); again.Card.Number != first.Card.Number || again.Payment.ID != first.Payment.ID {
			t.Fatal("the card changed")
		}
	}
	deleted, err := b.RemoveCard(ctx, first.Payment.CardID)
	if err != nil || deleted {
		t.Fatalf("a shown card was deleted: %v %v", deleted, err)
	}
}

func TestADiscardedPriceOpensANewPayment(t *testing.T) {
	_, b := cardBot(t)
	o := b.Order(1, 50_000)
	p := open(t, b, o, payments.KindCard).Payment
	if _, err := b.Pool.Exec(ctx, `update pay_orders set amount = 40000 where id = $1`, o.ID); err != nil {
		t.Fatal(err)
	}
	n := open(t, b, o, payments.KindCard).Payment
	old, _ := b.Payment(ctx, p.ID)
	if n.ID == p.ID || n.Price != 40_000 || old.State != payments.Failed {
		t.Fatalf("new %+v old %s", n, old.State)
	}
}

func TestAnOlderVersionsDecisionStands(t *testing.T) {
	_, b := cardBot(t)
	o := b.Order(1, 50_000)
	p := receipt(t, b, open(t, b, o, payments.KindCard).Payment, "rolled")
	// an older release knows only its own row
	if _, err := b.Pool.Exec(ctx, `update pay_payments set status = 'approved' where id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Approve(ctx, p.ID, admin); !errors.Is(err, payments.ErrDecided) {
		t.Fatalf("approve: %v", err)
	}
	if b.Times(o) != 0 || b.Balance(1) != 0 {
		t.Fatal("settled a second time")
	}
}
