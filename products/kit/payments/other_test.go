package payments_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/internal/paytest"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/wallet"
)

func TestStarsPayOncePerCharge(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.Save(payments.MethodInput{Kind: payments.KindStars, Values: map[string]string{payments.FieldRate: "1000"}})
	o := b.Order(1, 4500)
	p := open(t, b, o, payments.KindStars).Payment
	if p.Asked != 5 || p.AskedCurrency != "XTR" {
		t.Fatal(p.Asked, p.AskedCurrency)
	}
	load := payments.StarsPayload(p.ID)
	if !b.PreCheckout(ctx, 1, "XTR", 5, load) || b.PreCheckout(ctx, 2, "XTR", 5, load) ||
		b.PreCheckout(ctx, 1, "XTR", 4, load) || b.PreCheckout(ctx, 1, "IRT", 5, load) {
		t.Fatal("pre-checkout")
	}
	if _, _, err := b.StarsPaid(ctx, 1, "XTR", 4, load, "c1"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatal(err)
	}
	together(5, func(int) {
		if _, _, err := b.StarsPaid(ctx, 1, "XTR", 5, load, "c1"); err != nil {
			t.Error(err)
		}
	})
	if b.Times(o) != 1 {
		t.Fatal(b.Times(o))
	}
	// a second charge of the same payment is the admins' to refund
	if _, _, err := b.StarsPaid(ctx, 1, "XTR", 5, load, "c2"); !errors.Is(err, payments.ErrState) {
		t.Fatal(err)
	}
	// and one charge cannot pay two payments
	o2 := b.Order(1, 4500)
	p2 := open(t, b, o2, payments.KindStars).Payment
	if _, _, err := b.StarsPaid(ctx, 1, "XTR", 5, payments.StarsPayload(p2.ID), "c1"); !errors.Is(err, payments.ErrDuplicate) || b.Times(o2) != 0 {
		t.Fatal(err)
	}
}

func TestACryptoHashIsUsedOnce(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	b.Save(payments.MethodInput{Kind: payments.KindTON, Values: map[string]string{payments.FieldAddress: "UQAddressOfTheShop0000000"}})
	ton := func(user int64) payments.Payment {
		o, err := b.Orders.Create(ctx, user, "coin", 1_000_000_000, "TON", false)
		if err != nil {
			t.Fatal(err)
		}
		out := open(t, b, o, payments.KindTON)
		if out.Address == "" {
			t.Fatal("no address")
		}
		return out.Payment
	}
	p1, p2 := ton(1), ton(2)
	hash := "abcdefabcdefabcdef0123456789"
	if _, err := b.SubmitHash(ctx, p1.ID, 1, "short"); !errors.Is(err, payments.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := b.SubmitHash(ctx, p1.ID, 1, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SubmitHash(ctx, p2.ID, 2, hash); !errors.Is(err, payments.ErrDuplicate) {
		t.Fatal(err)
	}
	if _, err := b.SubmitReceipt(ctx, p2.ID, 2, "f", "u", "photo"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatal("a picture on a hash payment", err)
	}
}

func TestARefundHappensOnce(t *testing.T) {
	_, b := cardBot(t)
	o := b.Order(1, 5000)
	p := receipt(t, b, open(t, b, o, payments.KindCard).Payment, "r").ID
	if _, _, err := b.Approve(ctx, p, admin); err != nil {
		t.Fatal(err)
	}
	together(5, func(int) {
		_, _, err := b.Refund(ctx, p, admin, func(ctx context.Context, tx pgx.Tx, got payments.Payment) error {
			_, _, err := wallet.Apply(ctx, tx, wallet.Move{User: got.User, Currency: got.Currency, Delta: got.Price,
				Reason: wallet.ReasonRefund, PaymentID: got.ID})
			return err
		})
		if err != nil {
			t.Error(err)
		}
	})
	if b.Balance(1) != 5000 || payment(t, b, p).State != payments.Refunded {
		t.Fatal(b.Balance(1))
	}
	events, err := b.History(ctx, p)
	if err != nil || len(events) != 4 {
		t.Fatal(events, err)
	}
	if _, err := b.Pool.Exec(ctx, `delete from pay_events`); err == nil {
		t.Fatal("history can be erased")
	}
}

func TestAnAskForACardPaymentIsRefused(t *testing.T) {
	_, b := cardBot(t)
	p := open(t, b, b.Order(1, 5000), payments.KindCard).Payment
	if _, err := b.Check(ctx, p.ID); !errors.Is(err, payments.ErrState) {
		t.Fatal(err)
	}
}

func TestAdoptingKeepsWhatWasAndSwitchesNothingOn(t *testing.T) {
	db := paytest.New(t)
	b := db.Bot("i1", paytest.Opts{})
	earlier := []payments.Adopted{
		{Kind: payments.KindWallet, Enabled: true},
		{Kind: payments.KindCard, Enabled: true, Cards: []payments.CardInput{{Number: "۶۰۳۷-۹۹۱۲ ۳۴۵۶ ۷۸۹۰", Holder: "h", Enabled: true}}},
		{Kind: payments.KindTRON, Enabled: false, Values: map[string]string{payments.FieldAddress: "TAddr00000000000000000000"}},
	}
	together(4, func(int) {
		if err := b.Adopt(ctx, earlier); err != nil {
			t.Error(err)
		}
	})
	list, err := b.Methods(ctx)
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	cards, err := b.Cards(ctx)
	if err != nil || len(cards) != 1 || cards[0].Number != "6037991234567890" {
		t.Fatal(cards, err)
	}
	for _, m := range list {
		if m.Enabled != (m.Kind != payments.KindTRON) {
			t.Fatal(m.Kind, m.Enabled)
		}
	}
	// what the owner changes stays at the next start
	m, _ := b.Method(ctx, payments.KindCard)
	if _, err := b.SaveMethod(ctx, payments.MethodInput{Kind: payments.KindCard, Version: m.Version}); err != nil {
		t.Fatal(err)
	}
	if err := b.Adopt(ctx, earlier); err != nil {
		t.Fatal(err)
	}
	if m, _ = b.Method(ctx, payments.KindCard); m.Enabled {
		t.Fatal("switched on again")
	}
	if _, err := b.SaveMethod(ctx, payments.MethodInput{Kind: payments.KindCard, Version: m.Version - 1}); !errors.Is(err, payments.ErrState) {
		t.Fatal("a stale save", err)
	}
}
