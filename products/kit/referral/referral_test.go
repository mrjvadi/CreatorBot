package referral_test

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/internal/shoptest"
	"github.com/mrjvadi/products/kit/referral"
	"github.com/mrjvadi/products/kit/wallet"
)

func TestTheStartPayload(t *testing.T) {
	cases := map[string]int64{"ref_7": 7, "ref_": 0, "ref_-1": 0, "ref_+1": 0, "ref_7x": 0, "abc": 0, "ref_0": 0}
	for payload, want := range cases {
		if got, _ := referral.ParsePayload(payload); got != want {
			t.Errorf("%q: %d, want %d", payload, got, want)
		}
	}
	if referral.InviterOf("/start ref_9") != 9 || referral.InviterOf("ref_9") != 0 {
		t.Error("only /start carries an invitation")
	}
	if referral.Link("shop_bot", 9) != "https://t.me/shop_bot?start=ref_9" {
		t.Error(referral.Link("shop_bot", 9))
	}
}

type shop struct {
	t    *testing.T
	pool *pgxpool.Pool
	*referral.Program
}

func open(t *testing.T) (shop, func(string) shop) {
	connect := shoptest.New(t)
	in := func(instance string) shop {
		pool := connect(instance)
		return shop{t, pool, referral.New(referral.Config{DB: pool, NameColumn: "name"})}
	}
	return in("inst_A"), in
}

func (s shop) join(user, inviter int64) {
	s.t.Helper()
	_, err := s.pool.Exec(context.Background(), `insert into users (telegram_id, name, invited_by)
		values ($1, $1::bigint::text, `+referral.InviterSQL(1, 2)+`) on conflict (instance_id, telegram_id) do nothing`, user, inviter)
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s shop) switchOn() {
	s.t.Helper()
	_, err := s.pool.Exec(context.Background(), `insert into settings (key, value) values ('referral_on','1'), ('referral_percent','10')`)
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s shop) buy(order, buyer, paid int64) error {
	ctx := context.Background()
	return shoptest.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		return s.Reward(ctx, tx, referral.Purchase{Order: order, Buyer: buyer, Paid: paid, Currency: "IRT"})
	})
}

func (s shop) refund(order int64) {
	s.t.Helper()
	ctx := context.Background()
	if err := shoptest.Tx(ctx, s.pool, func(tx pgx.Tx) error { return s.Reverse(ctx, tx, order) }); err != nil {
		s.t.Fatal(err)
	}
}

func (s shop) balance(user int64) int64 {
	s.t.Helper()
	n, err := wallet.Balance(context.Background(), s.pool, user, "IRT")
	if err != nil {
		s.t.Fatal(err)
	}
	return n
}

func TestTheInviterIsPaidOncePerOrderAndRefundTakesItBack(t *testing.T) {
	s, _ := open(t)
	s.join(1, 0)
	s.join(2, 1)
	if err := s.buy(1, 2, 5000); err != nil || s.balance(1) != 0 {
		t.Fatal("paid while the program is off", err)
	}
	s.switchOn()
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.buy(2, 2, 5000)
		}()
	}
	wg.Wait()
	if s.balance(1) != 500 {
		t.Fatalf("balance %d after one order replayed", s.balance(1))
	}
	// the inviter spends most of it: the refund takes what is left, once
	if err := shoptest.Tx(context.Background(), s.pool, func(tx pgx.Tx) error {
		_, _, err := wallet.Apply(context.Background(), tx, wallet.Move{User: 1, Currency: "IRT", Delta: -400, Reason: wallet.ReasonPurchase})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s.refund(2)
	s.refund(2)
	if s.balance(1) != 0 {
		t.Fatal(s.balance(1))
	}
	paid, reversed, err := s.ReferralTotals(context.Background())
	if err != nil || paid["IRT"] != 500 || reversed["IRT"] != 100 {
		t.Fatal(paid, reversed, err)
	}
}

func TestNobodyInvitesThemselvesOrChangesTheirInviter(t *testing.T) {
	s, other := open(t)
	s.switchOn()
	s.join(1, 1) // self
	s.join(2, 0)
	s.join(2, 1)  // already a customer
	s.join(3, 99) // the inviter is not a customer
	for i, buyer := range []int64{1, 2, 3} {
		if err := s.buy(int64(i+1), buyer, 1000); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := s.Referrals(context.Background(), referral.Filter{}); err != nil || list == nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	s.join(4, 1)
	list, err := s.Referrals(context.Background(), referral.Filter{User: 1})
	if err != nil || len(list) != 1 || list[0].Invited != 1 || list[0].Name != "1" {
		t.Fatal(list, err)
	}
	b := other("inst_B")
	if n, err := b.ReferralCount(context.Background(), 1); err != nil || n != 0 {
		t.Fatal("another shop sees the invitation", n, err)
	}
}
