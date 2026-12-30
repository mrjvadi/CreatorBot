package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// TonCursor is how far the deposit watcher has read an account.
type TonCursor struct {
	LT   int64
	Hash string
}

// TonDeposit is one incoming transaction the watcher looked at.
type TonDeposit struct {
	TxHash  string
	LT      int64
	UTime   int64
	Source  string
	Amount  int64
	Comment string
	TopupID int64 // 0: none identified
	Outcome string
	Detail  string
}

// TonCursor reads the cursor for an account; a fresh account starts at zero.
func (s *Store) TonCursor(ctx context.Context, account string) (TonCursor, error) {
	var c TonCursor
	err := s.pool.QueryRow(ctx, `select lt, tx_hash from ton_cursor where account = $1`, account).Scan(&c.LT, &c.Hash)
	if err == pgx.ErrNoRows {
		return TonCursor{}, nil
	}
	return c, wrap("ton cursor", err)
}

// SetTonCursor moves the cursor forward. It never moves it back: two
// replicas racing leave the larger lt.
func (s *Store) SetTonCursor(ctx context.Context, account string, c TonCursor) error {
	_, err := s.pool.Exec(ctx, `
		insert into ton_cursor (account, lt, tx_hash) values ($1, $2, $3)
		on conflict (account) do update
		   set lt = excluded.lt, tx_hash = excluded.tx_hash, updated_at = now()
		 where ton_cursor.lt < excluded.lt`, account, c.LT, c.Hash)
	return wrap("set ton cursor", err)
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// RecordTonDeposit inserts d unless a row with its hash exists, and returns
// the row that is stored. created is true only for the call that inserted it.
func (s *Store) RecordTonDeposit(ctx context.Context, d TonDeposit) (stored TonDeposit, created bool, err error) {
	tag, err := s.pool.Exec(ctx, `
		insert into ton_deposits (tx_hash, lt, utime, source, amount_nano, comment, topup_id, outcome, detail, resolved_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, case when $8 = 'pending_credit' then null else now() end)
		on conflict (tx_hash) do nothing`,
		d.TxHash, d.LT, d.UTime, d.Source, d.Amount, d.Comment, nullID(d.TopupID), d.Outcome, d.Detail)
	if err != nil {
		return TonDeposit{}, false, wrap("record ton deposit", err)
	}
	stored, err = s.tonDeposit(ctx, d.TxHash)
	return stored, tag.RowsAffected() == 1, err
}

func (s *Store) tonDeposit(ctx context.Context, hash string) (TonDeposit, error) {
	var d TonDeposit
	var topup *int64
	err := s.pool.QueryRow(ctx, `
		select tx_hash, lt, utime, source, amount_nano, comment, topup_id, outcome, detail
		  from ton_deposits where tx_hash = $1`, hash).
		Scan(&d.TxHash, &d.LT, &d.UTime, &d.Source, &d.Amount, &d.Comment, &topup, &d.Outcome, &d.Detail)
	if topup != nil {
		d.TopupID = *topup
	}
	return d, wrap("ton deposit", err)
}

// ResolveTonDeposit gives a pending row its final outcome. Resolving a row
// that is already final is a no-op, so a replay cannot rewrite history.
func (s *Store) ResolveTonDeposit(ctx context.Context, hash, outcome, detail string) error {
	_, err := s.pool.Exec(ctx, `
		update ton_deposits set outcome = $2, detail = $3, resolved_at = now()
		 where tx_hash = $1 and outcome = 'pending_credit'`, hash, outcome, detail)
	return wrap("resolve ton deposit", err)
}

// PendingTonCredits lists deposits whose credit was started and not finished,
// oldest first: the watcher's resume pass.
func (s *Store) PendingTonCredits(ctx context.Context, limit int) ([]TonDeposit, error) {
	rows, err := s.pool.Query(ctx, `
		select tx_hash, lt, utime, source, amount_nano, comment, coalesce(topup_id, 0), outcome, detail
		  from ton_deposits where outcome = 'pending_credit' order by lt limit $1`, limit)
	if err != nil {
		return nil, wrap("pending ton credits", err)
	}
	defer rows.Close()
	var out []TonDeposit
	for rows.Next() {
		var d TonDeposit
		if err := rows.Scan(&d.TxHash, &d.LT, &d.UTime, &d.Source, &d.Amount, &d.Comment, &d.TopupID, &d.Outcome, &d.Detail); err != nil {
			return nil, wrap("scan ton deposit", err)
		}
		out = append(out, d)
	}
	return out, wrap("pending ton credits", rows.Err())
}

// AnnotateTopup sets the note of a top-up that is still pending, so the
// operator sees why it has not been paid. A decided top-up is left alone.
func (s *Store) AnnotateTopup(ctx context.Context, id int64, note string) error {
	_, err := s.pool.Exec(ctx, `update topups set note = $2 where id = $1 and state = 'pending'`, id, note)
	return wrap("annotate topup", err)
}

// ── operator list ──────────────────────────────────────────────────────────

// DepositRow is a deposit as the operator list shows it.
type DepositRow struct {
	TonDeposit
	Memo       string
	Requested  int64 // the matched top-up's amount; 0 when none matched
	CreatedAt  time.Time
	ResolvedAt time.Time
}

// DepositFilter narrows the operator list.
type DepositFilter struct {
	// Outcome is one outcome, "not_credited" for every row but credited ones,
	// "overpaid" for credited rows above the requested amount, or "" for all.
	Outcome string
	// Query matches part of the hash, the comment or the source address.
	Query string
}

// DepositOutcomes are the values ton_deposits.outcome can hold.
var DepositOutcomes = map[string]bool{
	"pending_credit": true, "credited": true, "underpaid": true, "no_memo": true,
	"unknown_memo": true, "already_decided": true, "bounced": true, "aborted": true,
	"wrong_asset": true, "predates_request": true, "not_final": true, "wallet_refused": true,
}

// TonDeposits lists deposits, newest first, with the total that matches f.
func (s *Store) TonDeposits(ctx context.Context, f DepositFilter, limit, offset int) ([]DepositRow, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where, args := " where true", []any{}
	switch f.Outcome {
	case "":
	case "not_credited":
		where += " and d.outcome <> 'credited'"
	case "overpaid":
		where += " and d.outcome = 'credited' and d.amount_nano > t.amount_minor"
	default:
		args = append(args, f.Outcome)
		where += fmt.Sprintf(" and d.outcome = $%d", len(args))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+escapeLike(strings.ToLower(q))+"%")
		n := len(args)
		where += fmt.Sprintf(` and (d.tx_hash like $%[1]d or lower(d.comment) like $%[1]d or lower(d.source) like $%[1]d or lower(coalesce(t.memo, '')) like $%[1]d)`, n)
	}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from ton_deposits d left join topups t on t.id = d.topup_id`+where, args...).Scan(&total); err != nil {
		return nil, 0, wrap("count ton deposits", err)
	}
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, `
		select d.tx_hash, d.lt, d.utime, d.source, d.amount_nano, d.comment, coalesce(d.topup_id, 0),
		       d.outcome, d.detail, coalesce(t.memo, ''), coalesce(t.amount_minor, 0), d.created_at, d.resolved_at
		  from ton_deposits d left join topups t on t.id = d.topup_id`+where+
		fmt.Sprintf(` order by d.lt desc, d.tx_hash limit $%d offset $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, wrap("ton deposits", err)
	}
	defer rows.Close()
	var out []DepositRow
	for rows.Next() {
		var d DepositRow
		var resolved *time.Time
		if err := rows.Scan(&d.TxHash, &d.LT, &d.UTime, &d.Source, &d.Amount, &d.Comment, &d.TopupID,
			&d.Outcome, &d.Detail, &d.Memo, &d.Requested, &d.CreatedAt, &resolved); err != nil {
			return nil, 0, wrap("scan ton deposit", err)
		}
		d.ResolvedAt = timeOrZero(resolved)
		out = append(out, d)
	}
	return out, total, wrap("ton deposits", rows.Err())
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// TonDepositTotals is what the deposit table says about money on chain.
type TonDepositTotals struct {
	Count int64 // every deposit row
	// Unmatched is the sum of deposits that were not credited, plus the excess
	// of credited ones that were overpaid (only the requested amount is
	// credited). pending_credit rows count here too: the money is on chain and
	// the ledger has not caught up yet.
	Unmatched int64
}

// TonDepositTotals sums the deposit table.
func (s *Store) TonDepositTotals(ctx context.Context) (TonDepositTotals, error) {
	var t TonDepositTotals
	err := s.pool.QueryRow(ctx, `
		select count(*),
		       coalesce(sum(case when d.outcome = 'credited'
		                         then greatest(d.amount_nano - coalesce(t.amount_minor, d.amount_nano), 0)
		                         else d.amount_nano end), 0)
		  from ton_deposits d left join topups t on t.id = d.topup_id`).Scan(&t.Count, &t.Unmatched)
	return t, wrap("ton deposit totals", err)
}

// ── reconciliation ─────────────────────────────────────────────────────────

// TonReconciliation is one reconciler run.
type TonReconciliation struct {
	At         time.Time
	Account    string
	OnChain    int64
	Credited   int64
	Unmatched  int64
	Difference int64
	Shortfall  int64
	Tolerance  int64
	ChainLT    int64
	CursorLT   int64
	Status     string
	Detail     string
}

// SaveTonReconciliation records a run. Runs are reports: they are kept.
func (s *Store) SaveTonReconciliation(ctx context.Context, r TonReconciliation) error {
	_, err := s.pool.Exec(ctx, `
		insert into ton_reconciliations (account, onchain_nano, credited_nano, unmatched_nano, difference_nano,
		       shortfall_nano, tolerance_nano, chain_lt, cursor_lt, status, detail)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		r.Account, r.OnChain, r.Credited, r.Unmatched, r.Difference, r.Shortfall, r.Tolerance,
		r.ChainLT, r.CursorLT, r.Status, r.Detail)
	return wrap("save ton reconciliation", err)
}

const reconciliationColumns = `at, account, onchain_nano, credited_nano, unmatched_nano, difference_nano,
	shortfall_nano, tolerance_nano, chain_lt, cursor_lt, status, detail`

func scanReconciliation(row pgx.Row) (r TonReconciliation, err error) {
	err = row.Scan(&r.At, &r.Account, &r.OnChain, &r.Credited, &r.Unmatched, &r.Difference, &r.Shortfall,
		&r.Tolerance, &r.ChainLT, &r.CursorLT, &r.Status, &r.Detail)
	return r, err
}

// LastTonReconciliation is the newest run; ok is false when there is none.
func (s *Store) LastTonReconciliation(ctx context.Context) (TonReconciliation, bool, error) {
	r, err := scanReconciliation(s.pool.QueryRow(ctx,
		`select `+reconciliationColumns+` from ton_reconciliations order by id desc limit 1`))
	if err == pgx.ErrNoRows {
		return TonReconciliation{}, false, nil
	}
	return r, err == nil, wrap("last ton reconciliation", err)
}

// TonReconciliations lists runs, newest first, with how many there are.
func (s *Store) TonReconciliations(ctx context.Context, limit, offset int) ([]TonReconciliation, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from ton_reconciliations`).Scan(&total); err != nil {
		return nil, 0, wrap("count ton reconciliations", err)
	}
	rows, err := s.pool.Query(ctx, `select `+reconciliationColumns+` from ton_reconciliations
		order by id desc limit $1 offset $2`, limit, max(0, offset))
	if err != nil {
		return nil, 0, wrap("ton reconciliations", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (TonReconciliation, error) { return scanReconciliation(r) })
	return out, total, wrap("ton reconciliations", err)
}
