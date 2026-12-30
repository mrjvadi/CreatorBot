package wallet_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
	"github.com/mrjvadi/products/kit/wallet"
)

const schema = `
do $$ begin if not exists (select 1 from pg_roles where rolname = 'wltest_app') then create role wltest_app nologin; end if; end $$;
create or replace function wltest_current_instance() returns text language sql stable as $$ select nullif(current_setting('wltest.instance', true), '') $$;
create table payments (instance_id text not null default wltest_current_instance(), id bigint generated always as identity, primary key (instance_id, id));
create table wallet_balances (
    instance_id text not null default wltest_current_instance(), telegram_id bigint not null,
    currency text not null, balance bigint not null default 0 check (balance >= 0),
    updated_at timestamptz not null default now(), primary key (instance_id, telegram_id, currency));
create table wallet_ledger (
    instance_id text not null default wltest_current_instance(), id bigint generated always as identity,
    telegram_id bigint not null, currency text not null, delta bigint not null check (delta <> 0),
    balance_after bigint not null check (balance_after >= 0), reason text not null,
    payment_id bigint, ref text not null default '', actor bigint, note text not null default '',
    created_at timestamptz not null default now(), primary key (instance_id, id),
    foreign key (instance_id, payment_id) references payments (instance_id, id));
create unique index wallet_ledger_once on wallet_ledger (instance_id, payment_id, reason) where payment_id is not null;
do $$ declare t text; begin
  foreach t in array array['payments','wallet_balances','wallet_ledger'] loop
    execute format('alter table %I enable row level security', t);
    execute format('alter table %I force row level security', t);
    execute format('create policy %I on %I using (instance_id = wltest_current_instance()) with check (instance_id = wltest_current_instance())', t || '_t', t);
  end loop; end $$;
grant select, insert on payments to wltest_app;
grant select, insert, update on wallet_balances to wltest_app;
grant select, insert on wallet_ledger to wltest_app;`

func open(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := testdb.New(t, testdb.Spec{Product: "wltest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "wltest_app",
		FS: fstest.MapFS{"0001_wallet.sql": {Data: []byte(schema)}}})
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "wltest.instance", IdentityFunc: "wltest_current_instance()", ID: "inst_A", MaxConns: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func apply(ctx context.Context, p *pgxpool.Pool, m wallet.Move) (int64, error) {
	tx, err := p.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, after, err := wallet.Apply(ctx, tx, m)
	if err != nil {
		return 0, err
	}
	return after, tx.Commit(ctx)
}

// V4: the balance never goes negative however many debits race.
func TestConcurrentDebitsNeverOverdrawAndTheLedgerSumsToTheBalance(t *testing.T) {
	ctx := context.Background()
	p := open(t)
	if _, err := apply(ctx, p, wallet.Move{User: 7, Currency: "IRT", Delta: 100, Reason: wallet.ReasonTopup}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var ok, refused atomic.Int32
	for range 25 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := apply(ctx, p, wallet.Move{User: 7, Currency: "IRT", Delta: -10, Reason: wallet.ReasonPurchase})
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, wallet.ErrInsufficient):
				refused.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 10 || refused.Load() != 15 {
		t.Fatalf("ok=%d refused=%d", ok.Load(), refused.Load())
	}
	bal, sum, err := wallet.Totals(ctx, p, 7, "IRT")
	if err != nil || bal != 0 || sum != 0 {
		t.Fatalf("balance=%d ledger=%d err=%v", bal, sum, err)
	}
}

func TestACreditTiedToAPaymentHappensOnceAndTheLedgerKeepsHistory(t *testing.T) {
	ctx := context.Background()
	p := open(t)
	var pid int64
	if err := p.QueryRow(ctx, `insert into payments default values returning id`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	m := wallet.Move{User: 3, Currency: "IRT", Delta: 500, Reason: wallet.ReasonTopup, PaymentID: pid}
	if _, err := apply(ctx, p, m); err != nil {
		t.Fatal(err)
	}
	if _, err := apply(ctx, p, m); !errors.Is(err, pgstore.ErrConflict) {
		t.Fatalf("second credit of one payment: %v", err)
	}
	if b, _ := wallet.Balance(ctx, p, 3, "IRT"); b != 500 {
		t.Fatalf("balance %d", b)
	}
	rows, err := wallet.Ledger(ctx, p, 3, "", 0, 10)
	if err != nil || len(rows) != 1 || rows[0].PaymentID != pid || rows[0].BalanceAfter != 500 {
		t.Fatalf("%+v %v", rows, err)
	}
	if _, err := p.Exec(ctx, `update wallet_ledger set delta = 1`); err == nil {
		t.Fatal("the app role could rewrite the ledger")
	}
	if _, err := apply(ctx, p, wallet.Move{User: 3, Currency: "IRT", Reason: wallet.ReasonTopup}); !errors.Is(err, wallet.ErrInvalid) {
		t.Fatalf("zero move: %v", err)
	}
	if _, err := apply(ctx, p, wallet.Move{User: 99, Currency: "IRT", Delta: -1, Reason: wallet.ReasonPurchase}); !errors.Is(err, wallet.ErrInsufficient) {
		t.Fatalf("debit with no wallet: %v", err)
	}
	m2, err := wallet.Balances(ctx, p, 3)
	if err != nil || m2["IRT"] != 500 {
		t.Fatal(m2, err)
	}
}
