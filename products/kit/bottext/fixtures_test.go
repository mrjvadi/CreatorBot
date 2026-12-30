package bottext

import (
	"context"
	"sync"
	"testing"
	"time"
)

// shop is a small but complete declaration.
func shop() Registry {
	amount := Var{Name: "amount", Label: "مبلغ", Sample: "250,000 تومان", Kind: KindMoney}
	card := Var{Name: "card", Label: "شمارهٔ کارت", Sample: "6037-0000-0000-0000", Kind: KindCode, Max: 40}
	return Registry{
		Start:   "welcome",
		Globals: UserVars(),
		Texts: []Text{
			{Key: "welcome", Group: "main", Title: "خوش‌آمد", When: "با /start", Default: "سلام <b>{first_name}</b>!"},
			{Key: "pay", Group: "pay", Title: "پرداخت", When: "پیش از پرداخت", Vars: []Var{amount, card},
				Required: []string{"amount", "card"}, Default: "مبلغ {amount} را به <code>{card}</code> بریزید."},
			{Key: "photo", Group: "main", Title: "کپشن", When: "زیر عکس", Default: "عکس شما", Max: MaxCaption},
		},
		Screens: []Screen{
			{ID: "welcome", Text: "welcome", Reply: true, Rows: [][]Button{
				{{Key: "btn.buy", Default: "خرید", To: "pay"}, {Key: "btn.help", Default: "راهنما"}}}},
			{ID: "pay", Text: "pay", Rows: [][]Button{
				{{Key: "plan.sample", Default: "پلن یک‌ماهه", Data: true}},
				{{Key: "btn.paid", Default: "پرداخت کردم", Fixed: true}},
				{{Key: "btn.back", Default: "بازگشت", To: BackScreen, Fixed: true}}}},
		},
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)} }

func newBook(t testing.TB, store Store, o Options) *Book {
	t.Helper()
	b, err := New(shop(), store, o)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// put stores an override without validation, as a store could hold it.
func override(t testing.TB, s Store, key, value string) {
	t.Helper()
	ctx := context.Background()
	snap, err := s.Load(ctx)
	if err == nil {
		_, err = s.Save(ctx, 1, snap.Version, map[string]Override{key: {Value: &value}})
	}
	if err != nil {
		t.Fatal(err)
	}
}

func render(t testing.TB, b *Book, key string, v Values) Rendered {
	t.Helper()
	r, err := b.Render(context.Background(), key, v)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func ptr(s string) *string { return &s }
