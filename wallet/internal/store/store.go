// Package store is the durable ledger, on Postgres, with pgx and hand-written
// SQL.
//
// No ORM. Two reasons, both learned from botpay rather than chosen by taste:
//
//   - botpay's row locks in two places were `db.Set("gorm:query_option", "FOR
//     UPDATE")`, a GORM v1 call that does nothing on GORM v2. The code read
//     correctly, its comment claimed a lock, and no lock existed. In plain SQL
//     `FOR UPDATE` is either in the statement or it is not.
//   - the invariants here are constraints and triggers, not struct tags.
//     AutoMigrate cannot create them and could drop them.
//
// The schema in migrations/0001_ledger.sql is the source of truth. This package
// writes to it; it never defines it.
//
// # What one posting does
//
// Every write goes through Post, and Post is one database transaction that:
//
//  1. locks the balance row of every account the movement touches, in sorted
//     order so two concurrent postings can never deadlock against each other;
//  2. checks the idempotency key *inside* that lock — not before it. Checking
//     first and locking second is exactly the race in botpay's Deduct, where
//     two identical retries could both miss the duplicate check and both debit;
//  3. validates the movement;
//  4. appends the entries, advancing each account's hash chain;
//  5. updates the balance projection from the same numbers.
//
// The database re-checks (3) with its own constraints, so even a write that
// never came through this package cannot create money.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

// GenesisHash starts every account's chain.
const GenesisHash = "genesis"

// ErrConflict reports an idempotency key reused for different work.
var ErrConflict = errors.New("store: idempotency key already used for a different transaction")

// ErrAccountNotFound reports an account that does not exist.
var ErrAccountNotFound = errors.New("store: unknown account")

// ErrInsufficientFunds reports a movement an account cannot cover.
var ErrInsufficientFunds = errors.New("store: insufficient funds")

// Store is the ledger backed by Postgres.
type Store struct {
	pool     *pgxpool.Pool
	registry *money.Registry
}

// Open connects and loads the asset registry from the database, so the running
// service and the schema always agree on what an asset is. A registry built in
// Go and a different one in SQL is a drift waiting to happen.
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	if err := checkRuntimeRole(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	s := &Store{pool: pool}
	if err := s.ReloadRegistry(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// FromPool wraps an existing pool, for tests and for a service that owns its
// own pool lifecycle.
func FromPool(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	s := &Store{pool: pool}
	if err := s.ReloadRegistry(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

// Registry returns the asset registry as the database defines it.
func (s *Store) Registry() *money.Registry { return s.registry }

// ReloadRegistry re-reads the assets table. Enabling an asset or taking away
// its withdrawability is a row update plus this call, not a deploy.
func (s *Store) ReloadRegistry(ctx context.Context) error {
	rows, err := s.pool.Query(ctx,
		`select asset, decimals, symbol, enabled, withdrawable from assets`)
	if err != nil {
		return fmt.Errorf("store: load assets: %w", err)
	}
	defer rows.Close()

	specs := make(map[money.Asset]money.Spec)
	for rows.Next() {
		var sp money.Spec
		if err := rows.Scan(&sp.Asset, &sp.Decimals, &sp.Symbol, &sp.Enabled, &sp.Withdrawable); err != nil {
			return fmt.Errorf("store: load assets: %w", err)
		}
		specs[sp.Asset] = sp
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store: load assets: %w", err)
	}
	if len(specs) == 0 {
		return fmt.Errorf("store: the assets table is empty; run the migrations")
	}
	s.registry = money.RegistryFromSpecs(specs)
	return nil
}

// ── accounts ───────────────────────────────────────────────────────────────

// OpenAccount creates an account. The balance row is created by a trigger, so
// an account always has one and no read has to cope with its absence.
func (s *Store) OpenAccount(ctx context.Context, a ledger.Account) error {
	if a.ID == "" {
		return fmt.Errorf("store: account id is required")
	}
	_, err := s.pool.Exec(ctx,
		`insert into accounts (id, owner, asset, type, allow_negative)
		 values ($1, $2, $3, $4, $5)`,
		string(a.ID), a.Owner, string(a.Asset), string(a.Type), a.AllowNegative)
	if err != nil {
		return fmt.Errorf("store: open account %q: %w", a.ID, err)
	}
	return nil
}

// Account reads an account.
func (s *Store) Account(ctx context.Context, id ledger.AccountID) (ledger.Account, error) {
	var a ledger.Account
	err := s.pool.QueryRow(ctx,
		`select id, owner, asset, type, allow_negative from accounts where id = $1`,
		string(id)).Scan(&a.ID, &a.Owner, &a.Asset, &a.Type, &a.AllowNegative)
	if errors.Is(err, pgx.ErrNoRows) {
		return ledger.Account{}, fmt.Errorf("%w %q", ErrAccountNotFound, id)
	}
	if err != nil {
		return ledger.Account{}, fmt.Errorf("store: read account %q: %w", id, err)
	}
	return a, nil
}

// Balance reads an account's projected balance.
func (s *Store) Balance(ctx context.Context, id ledger.AccountID) (money.Amount, error) {
	var asset money.Asset
	var minor int64
	err := s.pool.QueryRow(ctx,
		`select asset, minor from balances where account_id = $1`, string(id)).
		Scan(&asset, &minor)
	if errors.Is(err, pgx.ErrNoRows) {
		return money.Amount{}, fmt.Errorf("store: unknown account %q", id)
	}
	if err != nil {
		return money.Amount{}, fmt.Errorf("store: read balance %q: %w", id, err)
	}
	return money.New(asset, minor)
}

// Balances reads several balances at once, for a party holding one account per
// asset.
func (s *Store) Balances(ctx context.Context, ids []ledger.AccountID) (map[ledger.AccountID]money.Amount, error) {
	out := make(map[ledger.AccountID]money.Amount, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx,
		`select account_id, asset, minor from balances where account_id = any($1)`,
		accountStrings(ids))
	if err != nil {
		return nil, fmt.Errorf("store: read balances: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id ledger.AccountID
		var asset money.Asset
		var minor int64
		if err := rows.Scan(&id, &asset, &minor); err != nil {
			return nil, fmt.Errorf("store: read balances: %w", err)
		}
		amount, err := money.New(asset, minor)
		if err != nil {
			return nil, err
		}
		out[id] = amount
	}
	return out, rows.Err()
}

// ── posting ────────────────────────────────────────────────────────────────

// Post applies a transaction atomically. See the package comment for the order
// of operations and why it is that order.
func (s *Store) Post(ctx context.Context, tx ledger.Transaction) (ledger.PostResult, error) {
	if tx.IdempotencyKey == "" {
		return ledger.PostResult{}, fmt.Errorf("store: idempotency key is required")
	}
	if tx.ID == "" {
		return ledger.PostResult{}, fmt.Errorf("store: transaction id is required")
	}
	if tx.Reason == "" {
		return ledger.PostResult{}, fmt.Errorf("store: transaction %q: reason is required", tx.ID)
	}
	if len(tx.Entries) < 2 {
		return ledger.PostResult{}, fmt.Errorf("store: transaction %q: a movement needs at least two entries", tx.ID)
	}
	if tx.CreatedAt.IsZero() {
		tx.CreatedAt = time.Now().UTC()
	}

	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return ledger.PostResult{}, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	res, err := s.postWithin(ctx, dbTx, tx)
	if err != nil {
		return ledger.PostResult{}, err
	}
	if err := dbTx.Commit(ctx); err != nil {
		return ledger.PostResult{}, fmt.Errorf("store: commit: %w", err)
	}
	return res, nil
}

// postWithin applies a transaction inside a database transaction the caller
// already owns.
//
// It exists so that an operation which is more than one posting — placing a
// hold and recording it, capturing one and settling it — can put all of its
// writes in a single database transaction. Without it, a hold could be posted
// and then fail to be recorded, leaving funds in a hold account with nothing
// saying who may settle them.
//
// It does not commit. Whoever opened the transaction closes it.
func (s *Store) postWithin(ctx context.Context, dbTx pgx.Tx, tx ledger.Transaction) (ledger.PostResult, error) {
	// (1) Lock every touched account, in a fixed order. Sorting is what stops
	// two postings that share accounts from each holding what the other wants.
	locked, err := lockAccounts(ctx, dbTx, touchedAccounts(tx.Entries))
	if err != nil {
		return ledger.PostResult{}, err
	}

	// (2) Only now look for a replay. Reading this before taking the locks is
	// the race that let botpay's Deduct charge a retried payment twice.
	if existing, found, err := readByKey(ctx, dbTx, tx.IdempotencyKey); err != nil {
		return ledger.PostResult{}, err
	} else if found {
		if !sameEffect(existing, tx) {
			return ledger.PostResult{}, fmt.Errorf("%w: key %q belongs to transaction %s",
				ErrConflict, tx.IdempotencyKey, existing.ID)
		}
		return ledger.PostResult{Transaction: existing, Replayed: true}, nil
	}

	// (3) Validate against the locked state.
	staged, err := s.validate(tx, locked)
	if err != nil {
		return ledger.PostResult{}, err
	}

	// (4) and (5): append the entries and move the projection with them.
	if _, err := dbTx.Exec(ctx,
		`insert into transactions (id, idempotency_key, reason, created_at) values ($1, $2, $3, $4)`,
		string(tx.ID), tx.IdempotencyKey, tx.Reason, tx.CreatedAt); err != nil {
		return ledger.PostResult{}, fmt.Errorf("store: insert transaction: %w", err)
	}

	for _, e := range tx.Entries {
		state := locked[e.Account]
		after := staged[e.Account]

		state.chainSeq++
		hash := chainHash(state.chainSeq, string(tx.ID), string(e.Account),
			string(e.Amount.Asset()), e.Amount.Minor(), after.Minor(), state.chainHash)

		if _, err := dbTx.Exec(ctx,
			`insert into entries
			   (transaction_id, account_id, asset, minor, balance_after,
			    account_seq, prev_hash, hash, created_at)
			 values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			string(tx.ID), string(e.Account), string(e.Amount.Asset()), e.Amount.Minor(),
			after.Minor(), state.chainSeq, state.chainHash, hash, tx.CreatedAt); err != nil {
			return ledger.PostResult{}, fmt.Errorf("store: insert entry for %q: %w", e.Account, err)
		}

		state.chainHash = hash
		locked[e.Account] = state
	}

	for id, after := range staged {
		state := locked[id]
		if _, err := dbTx.Exec(ctx,
			`update balances
			    set minor = $2,
			        chain_seq = $3,
			        chain_hash = $4,
			        updated_seq = (select coalesce(max(seq), 0) from entries where account_id = $1)
			  where account_id = $1`,
			string(id), after.Minor(), state.chainSeq, state.chainHash); err != nil {
			return ledger.PostResult{}, fmt.Errorf("store: update balance %q: %w", id, err)
		}
	}

	return ledger.PostResult{Transaction: tx}, nil
}

// accountState is what a locked balance row tells us.
type accountState struct {
	asset         money.Asset
	kind          ledger.AccountType
	allowNegative bool
	balance       money.Amount
	chainSeq      int64
	chainHash     string
}

// lockAccounts takes a row lock on each account's balance, in sorted order.
func lockAccounts(ctx context.Context, tx pgx.Tx, ids []ledger.AccountID) (map[ledger.AccountID]accountState, error) {
	out := make(map[ledger.AccountID]accountState, len(ids))
	for _, id := range ids {
		var st accountState
		var minor int64
		err := tx.QueryRow(ctx,
			`select a.asset, a.type, b.allow_negative, b.minor, b.chain_seq, b.chain_hash
			   from balances b
			   join accounts a on a.id = b.account_id
			  where b.account_id = $1
			    for update of b`,
			string(id)).Scan(&st.asset, &st.kind, &st.allowNegative, &minor, &st.chainSeq, &st.chainHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("store: unknown account %q", id)
		}
		if err != nil {
			return nil, fmt.Errorf("store: lock account %q: %w", id, err)
		}
		st.balance, err = money.New(st.asset, minor)
		if err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, nil
}

// validate checks the movement against the locked state and returns the
// balance each account would end up with. Nothing is written until every check
// has passed, so a refused posting leaves the ledger exactly as it was.
func (s *Store) validate(tx ledger.Transaction, locked map[ledger.AccountID]accountState) (map[ledger.AccountID]money.Amount, error) {
	sums := make(map[money.Asset]money.Amount)
	staged := make(map[ledger.AccountID]money.Amount, len(locked))

	for i, e := range tx.Entries {
		st, ok := locked[e.Account]
		if !ok {
			return nil, fmt.Errorf("store: transaction %q entry %d: unknown account %q", tx.ID, i, e.Account)
		}
		if e.Amount.Asset() != st.asset {
			return nil, fmt.Errorf("store: transaction %q entry %d: account %q holds %s but the entry is %s",
				tx.ID, i, e.Account, st.asset, e.Amount.Asset())
		}
		if !s.registry.IsEnabled(st.asset) {
			return nil, fmt.Errorf("store: transaction %q entry %d: asset %s is not enabled", tx.ID, i, st.asset)
		}
		if e.Amount.IsZero() {
			return nil, fmt.Errorf("store: transaction %q entry %d: a zero entry carries no meaning", tx.ID, i)
		}
		if st.kind == ledger.TypeExternal && e.Amount.IsPositive() && !s.registry.IsWithdrawable(st.asset) {
			return nil, fmt.Errorf("store: transaction %q entry %d: %s may not leave the wallet", tx.ID, i, st.asset)
		}

		current, ok := staged[e.Account]
		if !ok {
			current = st.balance
		}
		next, err := current.Add(e.Amount)
		if err != nil {
			return nil, fmt.Errorf("store: transaction %q entry %d: %w", tx.ID, i, err)
		}
		staged[e.Account] = next

		running, ok := sums[e.Amount.Asset()]
		if !ok {
			running = money.Zero(e.Amount.Asset())
		}
		if running, err = running.Add(e.Amount); err != nil {
			return nil, fmt.Errorf("store: transaction %q: %w", tx.ID, err)
		}
		sums[e.Amount.Asset()] = running
	}

	for asset, sum := range sums {
		if !sum.IsZero() {
			return nil, fmt.Errorf("store: transaction %q is unbalanced in %s: entries sum to %d, must be 0",
				tx.ID, asset, sum.Minor())
		}
	}
	for id, next := range staged {
		if next.IsNegative() && !locked[id].allowNegative {
			return nil, fmt.Errorf("%w: transaction %q would leave %s account %q at %d",
				ErrInsufficientFunds, tx.ID, locked[id].kind, id, next.Minor())
		}
	}
	return staged, nil
}

// ── reads ──────────────────────────────────────────────────────────────────

// ByIdempotencyKey returns the transaction a key already produced.
//
// Outside a posting this is a plain read, for a caller that wants to know
// whether its earlier attempt landed. A caller that is about to post must not
// use it that way: Post does the same lookup under the locks it already holds,
// which is the only version of the check that cannot race.
func (s *Store) ByIdempotencyKey(ctx context.Context, key string) (ledger.Transaction, bool, error) {
	return readByKey(ctx, s.pool, key)
}

// querier is satisfied by both the pool and a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func readByKey(ctx context.Context, q querier, key string) (ledger.Transaction, bool, error) {
	var tx ledger.Transaction
	err := q.QueryRow(ctx,
		`select id, idempotency_key, reason, created_at from transactions where idempotency_key = $1`,
		key).Scan(&tx.ID, &tx.IdempotencyKey, &tx.Reason, &tx.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ledger.Transaction{}, false, nil
	}
	if err != nil {
		return ledger.Transaction{}, false, fmt.Errorf("store: read by key: %w", err)
	}
	tx.Entries, err = readEntries(ctx, q, tx.ID)
	if err != nil {
		return ledger.Transaction{}, false, err
	}
	return tx, true, nil
}

func readEntries(ctx context.Context, q querier, id ledger.TxID) ([]ledger.Entry, error) {
	rows, err := q.Query(ctx,
		`select account_id, asset, minor from entries where transaction_id = $1 order by seq`,
		string(id))
	if err != nil {
		return nil, fmt.Errorf("store: read entries: %w", err)
	}
	defer rows.Close()

	var entries []ledger.Entry
	for rows.Next() {
		var account ledger.AccountID
		var asset money.Asset
		var minor int64
		if err := rows.Scan(&account, &asset, &minor); err != nil {
			return nil, fmt.Errorf("store: read entries: %w", err)
		}
		amount, err := money.New(asset, minor)
		if err != nil {
			return nil, err
		}
		entries = append(entries, ledger.Entry{Account: account, Amount: amount})
	}
	return entries, rows.Err()
}

// AccountHistory returns an account's entries, newest first.
func (s *Store) AccountHistory(ctx context.Context, id ledger.AccountID, limit int) ([]HistoryRow, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx,
		`select e.seq, e.transaction_id, t.reason, e.asset, e.minor, e.balance_after, e.created_at
		   from entries e
		   join transactions t on t.id = e.transaction_id
		  where e.account_id = $1
		  order by e.seq desc
		  limit $2`,
		string(id), limit)
	if err != nil {
		return nil, fmt.Errorf("store: account history: %w", err)
	}
	defer rows.Close()

	var out []HistoryRow
	for rows.Next() {
		var r HistoryRow
		var asset money.Asset
		var minor, after int64
		if err := rows.Scan(&r.Seq, &r.TransactionID, &r.Reason, &asset, &minor, &after, &r.At); err != nil {
			return nil, fmt.Errorf("store: account history: %w", err)
		}
		if r.Amount, err = money.New(asset, minor); err != nil {
			return nil, err
		}
		if r.BalanceAfter, err = money.New(asset, after); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HistoryRow is one line of an account statement.
type HistoryRow struct {
	Seq           int64
	TransactionID ledger.TxID
	Reason        string
	Amount        money.Amount
	BalanceAfter  money.Amount
	At            time.Time
}

// ── audit ──────────────────────────────────────────────────────────────────

// Drift is an account whose stored balance disagrees with its entries.
type Drift struct {
	Account   ledger.AccountID
	Projected int64
	Derived   int64
}

// Audit recomputes every balance from the entries and reports the accounts
// that have drifted. In a correct system it returns nothing; running it is how
// the system proves that rather than assuming it.
func (s *Store) Audit(ctx context.Context) ([]Drift, error) {
	rows, err := s.pool.Query(ctx, `select account_id, projected, derived from derive_balances()`)
	if err != nil {
		return nil, fmt.Errorf("store: audit: %w", err)
	}
	defer rows.Close()
	var out []Drift
	for rows.Next() {
		var d Drift
		if err := rows.Scan(&d.Account, &d.Projected, &d.Derived); err != nil {
			return nil, fmt.Errorf("store: audit: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TotalByAsset sums every entry per asset. Because each transaction balances,
// every asset must total zero: what users hold is exactly what the external and
// system accounts owe. A non-zero row means value appeared from nowhere.
func (s *Store) TotalByAsset(ctx context.Context) (map[money.Asset]int64, error) {
	rows, err := s.pool.Query(ctx, `select asset, total from total_by_asset()`)
	if err != nil {
		return nil, fmt.Errorf("store: totals: %w", err)
	}
	defer rows.Close()
	out := make(map[money.Asset]int64)
	for rows.Next() {
		var asset money.Asset
		var total int64
		if err := rows.Scan(&asset, &total); err != nil {
			return nil, fmt.Errorf("store: totals: %w", err)
		}
		out[asset] = total
	}
	return out, rows.Err()
}

// ChainBreak describes where an account's hash chain stops being consistent.
type ChainBreak struct {
	Account    ledger.AccountID
	AccountSeq int64
	Reason     string
}

// VerifyChain walks one account's hash chain from the beginning and reports the
// first entry that does not line up.
//
// This is what makes a direct UPDATE on the entries table detectable: changing
// an amount changes that entry's hash, which no longer matches the stored one,
// and every later entry's prev_hash stops matching too.
func (s *Store) VerifyChain(ctx context.Context, id ledger.AccountID) (*ChainBreak, error) {
	rows, err := s.pool.Query(ctx,
		`select account_seq, transaction_id, asset, minor, balance_after, prev_hash, hash
		   from entries where account_id = $1 order by account_seq`,
		string(id))
	if err != nil {
		return nil, fmt.Errorf("store: verify chain: %w", err)
	}
	defer rows.Close()

	prevHash := GenesisHash
	var prevSeq int64

	for rows.Next() {
		var seq, minor, after int64
		var txID, asset, storedPrev, storedHash string
		if err := rows.Scan(&seq, &txID, &asset, &minor, &after, &storedPrev, &storedHash); err != nil {
			return nil, fmt.Errorf("store: verify chain: %w", err)
		}
		if seq != prevSeq+1 {
			return &ChainBreak{id, seq, fmt.Sprintf("sequence gap: expected %d, got %d", prevSeq+1, seq)}, nil
		}
		if storedPrev != prevHash {
			return &ChainBreak{id, seq, "prev_hash does not match the previous entry"}, nil
		}
		if want := chainHash(seq, txID, string(id), asset, minor, after, storedPrev); want != storedHash {
			return &ChainBreak{id, seq, "hash does not match the entry's contents — it was modified"}, nil
		}
		prevHash, prevSeq = storedHash, seq
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: verify chain: %w", err)
	}
	return nil, nil
}

// VerifyAllChains walks every account's chain and returns each break found.
func (s *Store) VerifyAllChains(ctx context.Context) ([]ChainBreak, error) {
	rows, err := s.pool.Query(ctx, `select id from accounts order by id`)
	if err != nil {
		return nil, fmt.Errorf("store: verify chains: %w", err)
	}
	var ids []ledger.AccountID
	for rows.Next() {
		var id ledger.AccountID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: verify chains: %w", err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: verify chains: %w", err)
	}

	var breaks []ChainBreak
	for _, id := range ids {
		b, err := s.VerifyChain(ctx, id)
		if err != nil {
			return nil, err
		}
		if b != nil {
			breaks = append(breaks, *b)
		}
	}
	return breaks, nil
}

// ── helpers ────────────────────────────────────────────────────────────────

// chainHash commits an entry to the one before it on the same account.
// Deterministic, and deliberately over the fields that carry meaning: change
// any of them and the hash changes.
func chainHash(seq int64, txID, account, asset string, minor, balanceAfter int64, prevHash string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%s|%s|%s|%d|%d|%s", seq, txID, account, asset, minor, balanceAfter, prevHash)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// touchedAccounts returns the distinct accounts of a movement, sorted. Sorting
// is not cosmetic: it is what gives every posting the same lock order.
func touchedAccounts(entries []ledger.Entry) []ledger.AccountID {
	seen := make(map[ledger.AccountID]struct{}, len(entries))
	out := make([]ledger.AccountID, 0, len(entries))
	for _, e := range entries {
		if _, ok := seen[e.Account]; ok {
			continue
		}
		seen[e.Account] = struct{}{}
		out = append(out, e.Account)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func accountStrings(ids []ledger.AccountID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}

// sameEffect reports whether a replayed transaction asks for exactly what the
// stored one already did.
func sameEffect(stored, replay ledger.Transaction) bool {
	if stored.Reason != replay.Reason || len(stored.Entries) != len(replay.Entries) {
		return false
	}
	for i := range stored.Entries {
		a, b := stored.Entries[i], replay.Entries[i]
		if a.Account != b.Account ||
			a.Amount.Asset() != b.Amount.Asset() ||
			a.Amount.Minor() != b.Amount.Minor() {
			return false
		}
	}
	return true
}
