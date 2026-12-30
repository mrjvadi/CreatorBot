package paytest

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/plain"
	"github.com/mrjvadi/products/kit/secretbox"
	"github.com/mrjvadi/products/kit/trackcode"
	"github.com/mrjvadi/products/kit/wallet"
)

// Key is the test's encryption key.
const Key = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

// Bot is one instance with its engine, its orders and what it was told.
type Bot struct {
	*payments.Engine
	Orders *plain.Store
	Pool   *pgxpool.Pool
	Clock  *Clock
	t      testing.TB

	mu        sync.Mutex
	Delivered []int64
	HeldList  []payments.Payment
	Unmatched []payments.Deposit
	Setups    []string
	Switches  map[string]bool
}

// Told methods implement payments.Events.
func (b *Bot) Submitted(context.Context, payments.Payment)      {}
func (b *Bot) Decided(context.Context, payments.Payment, int64) {}

// Held records a held payment.
func (b *Bot) Held(_ context.Context, p payments.Payment) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.HeldList = append(b.HeldList, p)
}

// GatewaySetup records a refused setup.
func (b *Bot) GatewaySetup(_ context.Context, kind, message string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Setups = append(b.Setups, kind+": "+message)
}

// Unmatched records a deposit that paid nothing.
func (b *Bot) unmatched(d payments.Deposit) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Unmatched = append(b.Unmatched, d)
}

type events struct{ *Bot }

func (e events) Unmatched(_ context.Context, d payments.Deposit) { e.unmatched(d) }

// Times is how often an order was delivered.
func (b *Bot) Times(order plain.Order) (n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range b.Delivered {
		if id == order.ID {
			n++
		}
	}
	return n
}

// Opts change how an engine is built.
type Opts struct {
	Drivers   []gateway.Driver
	Clock     *Clock
	PublicURL string
	Change    func(*payments.Config)
}

// Bot builds the engine of an instance.
func (d DB) Bot(instance string, o Opts) *Bot {
	d.t.Helper()
	pool := d.Pool(instance)
	box, err := secretbox.New(Key)
	if err != nil {
		d.t.Fatal(err)
	}
	if o.Clock == nil {
		o.Clock = NewClock()
	}
	b := &Bot{Pool: pool, Clock: o.Clock, t: d.t, Switches: map[string]bool{}}
	b.Orders = &plain.Store{DB: pool, Delivered: func(_ context.Context, order plain.Order, _ payments.Payment) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.Delivered = append(b.Delivered, order.ID)
	}}
	cfg := payments.Config{DB: pool, Instance: instance, Orders: b.Orders, Events: events{b}, Box: box, Drivers: o.Drivers,
		Switch: func(_ context.Context, key string) bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.Switches[key]
		},
		PublicURL: o.PublicURL, BotUser: "test_bot", Codes: trackcode.New("paytest:" + instance), Now: o.Clock.Now,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if o.Change != nil {
		o.Change(&cfg)
	}
	if b.Engine, err = payments.New(cfg); err != nil {
		d.t.Fatal(err)
	}
	return b
}

// On switches a feature.
func (b *Bot) On(keys ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, k := range keys {
		b.Switches[k] = true
	}
}

// Order makes a pending order in toman.
func (b *Bot) Order(user, amount int64) plain.Order {
	b.t.Helper()
	o, err := b.Orders.Create(context.Background(), user, "thing", amount, "IRT", false)
	if err != nil {
		b.t.Fatal(err)
	}
	return o
}

// Balance is a payer's wallet in toman.
func (b *Bot) Balance(user int64) int64 {
	b.t.Helper()
	n, err := wallet.Balance(context.Background(), b.Pool, user, "IRT")
	if err != nil {
		b.t.Fatal(err)
	}
	return n
}

// Save switches a method on with values.
func (b *Bot) Save(in payments.MethodInput) payments.Method {
	b.t.Helper()
	in.Enabled = true
	if old, err := b.Method(context.Background(), in.Kind); err == nil {
		in.Version = old.Version
	}
	m, err := b.SaveMethod(context.Background(), in)
	if err != nil {
		b.t.Fatal(err)
	}
	return m
}

// Card adds a card to the card method, making the method first.
func (b *Bot) Card(number string, dailyCap int64) int64 {
	b.t.Helper()
	if _, err := b.Method(context.Background(), payments.KindCard); err != nil {
		b.Save(payments.MethodInput{Kind: payments.KindCard})
	}
	id, err := b.SaveCard(context.Background(), payments.CardInput{Number: number, Holder: "holder", DailyCap: dailyCap, Enabled: true})
	if err != nil {
		b.t.Fatal(err)
	}
	return id
}
