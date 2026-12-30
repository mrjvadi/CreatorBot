package notify_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// deposit records a chain transfer against a top-up the way the watcher does.
func (f *fixture) deposit(n int, topup int64, nano int64, outcome string, at time.Time) {
	f.t.Helper()
	_, err := f.pool.Exec(f.ctx, `insert into ton_deposits (tx_hash, lt, utime, amount_nano, topup_id, outcome, created_at)
		values ($1, $2, $3, $4, $5, $6, $7)`, fmt.Sprintf("%064x", n), n, at.Unix(), nano, topup, outcome, at)
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestUnderpaidDepositIsAnnouncedOncePerDeposit(t *testing.T) {
	f, _, sw, fs := topupRig(t, nil)
	id := f.topup("user:42", "pending", 2_000_000_000, "", T0)
	f.deposit(1, id, 500_000_000, "underpaid", T0.Add(-time.Minute))
	sweep := func() {
		t.Helper()
		if _, err := sw.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	fs.errs = []error{errors.New("network down")}
	sweep() // fails, released
	sweep()
	sweep()
	if fs.count() != 1 {
		t.Fatalf("%d messages: %+v", fs.count(), fs.sent)
	}
	m := fs.sent[0]
	for _, want := range []string{"0.5 TON", "2 TON", "اضافه نشده", "پشتیبانی"} {
		if m.chat != 42 || !strings.Contains(m.text, want) {
			t.Fatalf("missing %q: %+v", want, m)
		}
	}
	f.deposit(2, id, 700_000_000, "underpaid", T0.Add(-time.Second))
	sweep()
	sweep()
	if fs.count() != 2 || !strings.Contains(fs.sent[1].text, "0.7 TON") {
		t.Fatalf("a second deposit: %+v", fs.sent)
	}
	var state string
	var credited int
	if err := f.pool.QueryRow(f.ctx, `select state::text from topups where id = $1`, id).Scan(&state); err != nil || state != "pending" {
		t.Fatal(state, err)
	}
	if err := f.pool.QueryRow(f.ctx, `select count(*) from underpaid_notices where sent_at is not null`).Scan(&credited); err != nil || credited != 2 {
		t.Fatal(credited, err)
	}
}

func TestOldOrSettledUnderpaymentsAreNotNews(t *testing.T) {
	f, _, sw, fs := topupRig(t, nil)
	old := f.topup("user:42", "pending", 2_000_000_000, "", T0)
	f.deposit(1, old, 1, "underpaid", T0.Add(-72*time.Hour))
	done := f.topup("user:43", "rejected", 2_000_000_000, "", T0.Add(-72*time.Hour))
	f.deposit(2, done, 1, "underpaid", T0.Add(-time.Minute))
	other := f.topup("user:44", "pending", 2_000_000_000, "", T0)
	f.deposit(3, other, 1, "unknown_memo", T0.Add(-time.Minute))
	if _, err := sw.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fs.count() != 0 {
		t.Fatalf("%+v", fs.sent)
	}
}
