package store_test

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/creator/internal/store"
)

var memoShape = regexp.MustCompile(`^TP-[0-9A-HJKMNP-TV-Z]{8}$`)
var oldMemoShape = regexp.MustCompile(`^TP-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func rawPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.New(context.Background(), os.Getenv("CREATOR_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func hash(n byte) string { return strings.Repeat(string("0123456789abcdef"[n%16]), 64) }

func TestEveryTopupGetsAnUnguessableUniqueMemo(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		tp, err := s.RequestTopup(ctx, "user:1", ton(1_000_000_000), "ton", "")
		if err != nil {
			t.Fatal(err)
		}
		if !memoShape.MatchString(tp.Memo) || seen[tp.Memo] {
			t.Fatalf("memo %q (seen before: %v)", tp.Memo, seen[tp.Memo])
		}
		seen[tp.Memo] = true
		got, err := s.TopupByMemo(ctx, tp.Memo)
		if err != nil || got.ID != tp.ID {
			t.Fatalf("by memo: %+v %v", got, err)
		}
	}
	// Rows made before migration 0016 keep their uuid memo and still read back.
	oldMemo := "TP-3f2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5b"
	if !oldMemoShape.MatchString(oldMemo) {
		t.Fatal("test uuid")
	}
	if _, err := rawPool(t).Exec(ctx, `insert into topups (user_id, amount_minor, amount_asset, method, memo) values ('user:8', 1, 'TON', 'x', $1)`, oldMemo); err != nil {
		t.Fatalf("a uuid memo is refused: %v", err)
	}
	if got, err := s.TopupByMemo(ctx, oldMemo); err != nil || got.Memo != oldMemo {
		t.Fatalf("old memo: %+v %v", got, err)
	}
	if _, err := rawPool(t).Exec(ctx, `insert into topups (user_id, amount_minor, amount_asset, method, memo) values ('user:8', 1, 'TON', 'x', 'TP-7k3q9mxa')`); err == nil {
		t.Fatal("a non-canonical (lower-case) short memo was accepted")
	}
	if _, err := rawPool(t).Exec(ctx, `insert into topups (user_id, amount_minor, amount_asset, method, memo) values ('user:8', 1, 'TON', 'x', 'TP-7K3Q9MXO')`); err == nil {
		t.Fatal("a short memo with a letter O was accepted")
	}
	if _, err := s.TopupByMemo(ctx, "TP-00000000-0000-4000-8000-000000000000"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown memo: %v", err)
	}
	// The database refuses a duplicate or a malformed memo even from raw SQL.
	pool := rawPool(t)
	var any string
	for m := range seen {
		any = m
		break
	}
	if _, err := pool.Exec(ctx, `insert into topups (user_id, amount_minor, amount_asset, method, memo) values ('user:9', 1, 'TON', 'x', $1)`, any); err == nil {
		t.Fatal("duplicate memo accepted")
	}
	if _, err := pool.Exec(ctx, `insert into topups (user_id, amount_minor, amount_asset, method, memo) values ('user:9', 1, 'TON', 'x', 'TP-17')`); err == nil {
		t.Fatal("malformed memo accepted")
	}
	// An insert that names no memo (an older creator) still gets a valid one.
	var m string
	if err := pool.QueryRow(ctx, `insert into topups (user_id, amount_minor, amount_asset, method) values ('user:9', 1, 'TON', 'x') returning memo`).Scan(&m); err != nil || !oldMemoShape.MatchString(m) {
		t.Fatalf("default memo %q %v", m, err)
	}
}

// The expression migration 0010 backfills with, on a scratch table.
func TestTheMemoBackfillGivesEveryOldRowADistinctValidMemo(t *testing.T) {
	_ = open(t)
	ctx := context.Background()
	pool := rawPool(t)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `create temp table old_topups (id int, memo text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `insert into old_topups select g, null from generate_series(1, 50) g`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `update old_topups set memo = 'TP-' || gen_random_uuid() where memo is null`); err != nil {
		t.Fatal(err)
	}
	var distinct, bad int
	if err := conn.QueryRow(ctx, `select count(distinct memo), count(*) filter (where memo !~ '^TP-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$') from old_topups`).Scan(&distinct, &bad); err != nil {
		t.Fatal(err)
	}
	if distinct != 50 || bad != 0 {
		t.Fatalf("distinct %d bad %d", distinct, bad)
	}
}

func TestTopupStateMachineClaimThenDecide(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tp, _ := s.RequestTopup(ctx, "user:1", ton(1_000_000_000), "ton", "")

	// Approval needs the claim first.
	if _, err := s.DecideTopup(ctx, tp.ID, true, "w", ""); !errors.Is(err, store.ErrStateMoved) {
		t.Fatalf("approve without a claim: %v", err)
	}
	if c, err := s.ClaimTopup(ctx, tp.ID, "system:treasury"); err != nil || c.State != store.TopupCrediting || !c.DecidedAt.IsZero() {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := s.ClaimTopup(ctx, tp.ID, "system:treasury"); !errors.Is(err, store.ErrStateMoved) {
		t.Fatalf("second claim: %v", err)
	}
	// A reject cannot land on a claimed request.
	if _, err := s.DecideTopup(ctx, tp.ID, false, "op", ""); !errors.Is(err, store.ErrStateMoved) {
		t.Fatalf("reject of a crediting request: %v", err)
	}
	// A claimed request counts as pending for the operator's list and the stats.
	if l, _, _ := s.Topups(ctx, store.TopupFilter{PendingOnly: true}, 10, 0); len(l) != 1 {
		t.Fatal("a crediting request should still be listed as pending")
	}
	if c, _ := s.Counts(ctx); c.PendingTopups != 1 {
		t.Fatalf("pending topups %d", c.PendingTopups)
	}
	// Give it back, then claim and finish it.
	if r, err := s.ReleaseTopup(ctx, tp.ID, "refused"); err != nil || r.State != store.TopupPending || r.Note != "refused" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := s.ReleaseTopup(ctx, tp.ID, "again"); !errors.Is(err, store.ErrStateMoved) {
		t.Fatalf("release of a pending request: %v", err)
	}
	if _, err := s.ClaimTopup(ctx, tp.ID, "system:treasury"); err != nil {
		t.Fatal(err)
	}
	if d, err := s.DecideTopup(ctx, tp.ID, true, "w", "ok"); err != nil || d.State != store.TopupApproved || d.DecidedAt.IsZero() {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := s.ReleaseTopup(ctx, tp.ID, "late"); !errors.Is(err, store.ErrStateMoved) {
		t.Fatal("an approved request was released")
	}
	// AnnotateTopup touches only a pending request.
	tp2, _ := s.RequestTopup(ctx, "user:2", ton(1), "ton", "")
	_ = s.AnnotateTopup(ctx, tp2.ID, "note")
	_ = s.AnnotateTopup(ctx, tp.ID, "should not stick")
	if got, _ := s.Topup(ctx, tp2.ID); got.Note != "note" {
		t.Fatal("pending request not annotated")
	}
	if got, _ := s.Topup(ctx, tp.ID); got.Note != "ok" {
		t.Fatalf("a decided request's note changed: %q", got.Note)
	}
}

func dep(h string, lt int64, topup int64, outcome string) store.TonDeposit {
	return store.TonDeposit{TxHash: h, LT: lt, UTime: 1, Source: "0:ab", Amount: 5, Comment: "c", TopupID: topup, Outcome: outcome}
}

func TestTonDepositsClaimResolveAndTheOneCreditIndex(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	pool := rawPool(t)
	if _, err := pool.Exec(ctx, `truncate ton_deposits, ton_cursor cascade`); err != nil {
		t.Fatal(err)
	}
	a, _ := s.RequestTopup(ctx, "user:1", ton(5), "ton", "")
	b, _ := s.RequestTopup(ctx, "user:2", ton(5), "ton", "")

	got, created, err := s.RecordTonDeposit(ctx, dep(hash(1), 10, a.ID, "pending_credit"))
	if err != nil || !created || got.Outcome != "pending_credit" || got.TopupID != a.ID {
		t.Fatalf("%+v %v %v", got, created, err)
	}
	// The same hash again is not created and returns the stored row, whatever it says.
	again, created, err := s.RecordTonDeposit(ctx, dep(hash(1), 10, a.ID, "no_memo"))
	if err != nil || created || again.Outcome != "pending_credit" {
		t.Fatalf("%+v %v %v", again, created, err)
	}
	// A second transaction cannot also be paying request a.
	if _, _, err := s.RecordTonDeposit(ctx, dep(hash(2), 11, a.ID, "pending_credit")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second claim for one top-up: %v", err)
	}
	// ...but it can be recorded as not credited, and another top-up can have its own.
	if _, created, err := s.RecordTonDeposit(ctx, dep(hash(2), 11, a.ID, "already_decided")); err != nil || !created {
		t.Fatalf("%v %v", created, err)
	}
	if _, created, err := s.RecordTonDeposit(ctx, dep(hash(3), 12, b.ID, "pending_credit")); err != nil || !created {
		t.Fatalf("%v %v", created, err)
	}
	// No top-up at all (no memo) is fine, and many of them are.
	for i := byte(4); i < 7; i++ {
		if _, created, err := s.RecordTonDeposit(ctx, dep(hash(i), int64(i)*10, 0, "no_memo")); err != nil || !created {
			t.Fatalf("%v %v", created, err)
		}
	}

	pend, err := s.PendingTonCredits(ctx, 10)
	if err != nil || len(pend) != 2 || pend[0].LT != 10 {
		t.Fatalf("%+v %v", pend, err)
	}
	if err := s.ResolveTonDeposit(ctx, hash(1), "credited", "done"); err != nil {
		t.Fatal(err)
	}
	// Resolving is one-way: a final row is never rewritten.
	if err := s.ResolveTonDeposit(ctx, hash(1), "wallet_refused", "late"); err != nil {
		t.Fatal(err)
	}
	var out, detail string
	var resolved bool
	if err := pool.QueryRow(ctx, `select outcome, detail, resolved_at is not null from ton_deposits where tx_hash = $1`, hash(1)).Scan(&out, &detail, &resolved); err != nil {
		t.Fatal(err)
	}
	if out != "credited" || detail != "done" || !resolved {
		t.Fatalf("%s %s %v", out, detail, resolved)
	}
	// Once credited, a still-credited row keeps blocking a second payment.
	if _, _, err := s.RecordTonDeposit(ctx, dep(hash(7), 70, a.ID, "pending_credit")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("%v", err)
	}
	// The database refuses a bad hash and an unknown outcome.
	if _, _, err := s.RecordTonDeposit(ctx, dep("ABC", 80, 0, "no_memo")); err == nil {
		t.Fatal("bad hash accepted")
	}
	if _, _, err := s.RecordTonDeposit(ctx, dep(hash(8), 80, 0, "mystery")); err == nil {
		t.Fatal("unknown outcome accepted")
	}
	if _, created, err := s.RecordTonDeposit(ctx, dep(hash(9), 90, 0, "wallet_refused")); err != nil || !created {
		t.Fatalf("wallet_refused: %v %v", created, err)
	}
}

func TestTonCursorOnlyMovesForward(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if _, err := rawPool(t).Exec(ctx, `truncate ton_cursor`); err != nil {
		t.Fatal(err)
	}
	if c, err := s.TonCursor(ctx, "0:aa"); err != nil || c.LT != 0 || c.Hash != "" {
		t.Fatalf("fresh cursor %+v %v", c, err)
	}
	for _, c := range []store.TonCursor{{LT: 10, Hash: "a"}, {LT: 30, Hash: "c"}, {LT: 20, Hash: "b"}, {LT: 30, Hash: "z"}} {
		if err := s.SetTonCursor(ctx, "0:aa", c); err != nil {
			t.Fatal(err)
		}
	}
	if c, _ := s.TonCursor(ctx, "0:aa"); c.LT != 30 || c.Hash != "c" {
		t.Fatalf("cursor went backwards or was rewritten: %+v", c)
	}
	if err := s.SetTonCursor(ctx, "0:bb", store.TonCursor{LT: 5, Hash: "x"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.TonCursor(ctx, "0:aa"); c.LT != 30 {
		t.Fatal("cursors of two accounts are mixed up")
	}
}

func TestTonDepositListTotalsAndReconciliations(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	pool := rawPool(t)
	if _, err := pool.Exec(ctx, `truncate ton_deposits, ton_cursor, ton_reconciliations cascade`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `truncate ton_reconciliations`) })
	a, _ := s.RequestTopup(ctx, "user:1", ton(5), "ton", "")
	rec := func(h string, lt int64, topup int64, outcome string, amount int64, comment string) {
		t.Helper()
		d := dep(h, lt, topup, outcome)
		d.Amount, d.Comment = amount, comment
		if _, _, err := s.RecordTonDeposit(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	rec(hash(1), 10, a.ID, "credited", 8, a.Memo) // overpaid by 3
	rec(hash(2), 20, 0, "no_memo", 7, "")
	rec(hash(3), 30, 0, "unknown_memo", 2, "hello_100%")

	rows, total, err := s.TonDeposits(ctx, store.DepositFilter{Outcome: "not_credited"}, 10, 0)
	if err != nil || total != 2 || len(rows) != 2 || rows[0].LT != 30 {
		t.Fatalf("%+v %d %v", rows, total, err)
	}
	rows, total, _ = s.TonDeposits(ctx, store.DepositFilter{}, 1, 1)
	if total != 3 || len(rows) != 1 || rows[0].LT != 20 {
		t.Fatalf("paging: %+v %d", rows, total)
	}
	rows, _, _ = s.TonDeposits(ctx, store.DepositFilter{Outcome: "credited"}, 10, 0)
	if len(rows) != 1 || rows[0].Memo != a.Memo || rows[0].TopupID != a.ID || rows[0].ResolvedAt.IsZero() {
		t.Fatalf("%+v", rows)
	}
	// Overpaid is its own filter, and every matched row carries the request.
	if rows, n, err := s.TonDeposits(ctx, store.DepositFilter{Outcome: "overpaid"}, 10, 0); err != nil || n != 1 || rows[0].Requested != 5 {
		t.Fatalf("overpaid: %+v %d %v", rows, n, err)
	}
	// LIKE wildcards in the search are literal.
	if _, n, _ := s.TonDeposits(ctx, store.DepositFilter{Query: "hell_"}, 10, 0); n != 0 {
		t.Fatalf("underscore acted as a wildcard: %d", n)
	}
	if _, n, _ := s.TonDeposits(ctx, store.DepositFilter{Query: "100%"}, 10, 0); n != 1 {
		t.Fatalf("literal percent: %d", n)
	}

	tot, err := s.TonDepositTotals(ctx)
	if err != nil || tot.Count != 3 || tot.Unmatched != 3+7+2 {
		t.Fatalf("%+v %v", tot, err)
	}

	if _, ok, err := s.LastTonReconciliation(ctx); err != nil || ok {
		t.Fatalf("empty: %v %v", ok, err)
	}
	for i := int64(1); i <= 2; i++ {
		if err := s.SaveTonReconciliation(ctx, store.TonReconciliation{Account: "0:x", OnChain: i, Status: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	last, ok, err := s.LastTonReconciliation(ctx)
	if err != nil || !ok || last.OnChain != 2 {
		t.Fatalf("%+v %v %v", last, ok, err)
	}
	// Old runs are kept, and the history lists them newest first.
	if _, err := pool.Exec(ctx, `update ton_reconciliations set at = now() - interval '1 year' where onchain_nano = 1`); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTonReconciliation(ctx, store.TonReconciliation{Account: "0:x", OnChain: 3, Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	runs, n, err := s.TonReconciliations(ctx, 2, 1)
	if err != nil || n != 3 || len(runs) != 2 || runs[0].OnChain != 2 || runs[1].OnChain != 1 {
		t.Fatalf("history: %+v of %d, %v", runs, n, err)
	}
	if err := s.SaveTonReconciliation(ctx, store.TonReconciliation{Account: "0:x", Status: "bogus"}); err == nil {
		t.Fatal("a status outside the list was stored")
	}
}
