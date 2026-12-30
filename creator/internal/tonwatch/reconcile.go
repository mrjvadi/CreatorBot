package tonwatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// Credited reads what the wallet ledger has taken from the outside world's TON
// account (chain:ton), in nanoton: the sum of automatic deposits credited,
// LESS what withdrawals have sent back to it. A withdrawal the operator
// approved posts its payout to chain:ton (making it less negative), so this is
// already the net: the figure the deposit address should hold, give or take
// network fees. It can only be negative if more has been paid out than the
// chain ever delivered (see Payouts and wallet/WITHDRAW.md, known risks).
type Credited interface {
	ChainCredited(ctx context.Context) (int64, error)
}

// PayoutTotals is what the wallet knows about withdrawals, in nanoton. A
// payout is the amount the operator sends on-chain (the request minus the
// platform's fee).
type PayoutTotals struct {
	// PendingPayout is waiting for an operator. The operator may already have
	// sent it by hand (they send first, then approve in the panel), so the
	// chain can be lower than the ledger by up to this much without anything
	// being wrong.
	PendingPayout int64
	// SentCount is how many payouts have been approved. Each cost the
	// operator's wallet a network fee the ledger does not record.
	SentCount int64
	// SentPayout is the total already posted to chain:ton.
	SentPayout int64
}

// Payouts reads the wallet's withdrawal totals. It is optional: without it
// the reconciler behaves as it did before withdrawals existed.
type Payouts interface {
	Payouts(ctx context.Context) (PayoutTotals, error)
}

// RecStore is the reconciler's persistence.
type RecStore interface {
	TonDepositTotals(ctx context.Context) (store.TonDepositTotals, error)
	TonCursor(ctx context.Context, account string) (store.TonCursor, error)
	SaveTonReconciliation(ctx context.Context, r store.TonReconciliation) error
}

// ReconcileConfig is the reconciler's settings.
type ReconcileConfig struct {
	Account Address
	Every   time.Duration // between runs; default 10 minutes
	// BaseTolerance and FeePerDeposit make the allowance for what TON charges
	// the receiving account (gas, storage): BaseTolerance + FeePerDeposit x
	// the number of deposits seen. Nanoton.
	BaseTolerance int64
	FeePerDeposit int64
	Timeout       time.Duration // per run; default 30s
}

func (c *ReconcileConfig) defaults() {
	if c.Every <= 0 {
		c.Every = 10 * time.Minute
	}
	if c.BaseTolerance <= 0 {
		c.BaseTolerance = 50_000_000 // 0.05 TON
	}
	if c.FeePerDeposit <= 0 {
		c.FeePerDeposit = 10_000_000 // 0.01 TON, far above the real gas of a wallet receiving a transfer
	}
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
}

// Reconciler compares the deposit address's on-chain balance with the ledger.
// It only reads; it never moves money and never touches the watcher.
type Reconciler struct {
	cfg  ReconcileConfig
	bal  BalanceSource
	cred Credited
	pay  Payouts
	st   RecStore
	now  func() time.Time
	log  *slog.Logger

	sleep func(ctx context.Context, d time.Duration) error
}

// NewReconciler builds a reconciler.
func NewReconciler(cfg ReconcileConfig, b BalanceSource, c Credited, st RecStore, now func() time.Time, log *slog.Logger) (*Reconciler, error) {
	if b == nil || c == nil || st == nil || now == nil || log == nil {
		return nil, fmt.Errorf("tonwatch: balance source, ledger view, store, clock and logger are required")
	}
	cfg.defaults()
	return &Reconciler{cfg: cfg, bal: b, cred: c, st: st, now: now, log: log, sleep: sleepCtx}, nil
}

// WithPayouts gives the reconciler the wallet's withdrawal totals. Without
// them a payout the operator sent before approving it looks like a loss, and
// the network fees of approved payouts accumulate into a false shortfall.
func (r *Reconciler) WithPayouts(p Payouts) *Reconciler {
	r.pay = p
	return r
}

// Run reconciles until ctx ends. A failing run is logged and recorded, never
// fatal; a panic in one run is contained.
func (r *Reconciler) Run(ctx context.Context) {
	first := min(r.cfg.Every, 30*time.Second)
	if r.sleep(ctx, first) != nil {
		return
	}
	for {
		r.safeOnce(ctx)
		if r.sleep(ctx, r.cfg.Every) != nil {
			return
		}
	}
}

func (r *Reconciler) safeOnce(ctx context.Context) {
	defer func() {
		if p := recover(); p != nil {
			r.log.Error("ton reconcile panicked", "panic", fmt.Sprint(p))
		}
	}()
	rctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	if _, err := r.Once(rctx); err != nil && ctx.Err() == nil {
		r.log.Warn("ton reconcile failed", "err", err)
	}
}

// Once makes one comparison, records it and returns it.
//
// Order matters. The ledger side (credited, deposit totals, the watcher's
// cursor) is read BEFORE the chain: a deposit that lands in between only makes
// the chain larger, which is the harmless direction. Read the other way round
// a deposit credited between the two reads would look like money the chain
// does not hold.
func (r *Reconciler) Once(ctx context.Context) (store.TonReconciliation, error) {
	res := store.TonReconciliation{At: r.now(), Account: r.cfg.Account.Raw()}
	fail := func(stage string, err error) (store.TonReconciliation, error) {
		res.Status, res.Detail = creatorv1.ReconcileError, stage+": "+err.Error()
		if serr := r.st.SaveTonReconciliation(ctx, res); serr != nil {
			err = errors.Join(err, fmt.Errorf("record: %w", serr))
		}
		return res, fmt.Errorf("%s: %w", stage, err)
	}

	// Withdrawal totals first, then the ledger, then the chain. Read this way
	// round an approval that lands in between can only make the cover larger
	// (harmless); read after the ledger, the ledger would already have dropped
	// the payout while the cover was gone, and a payout the operator really
	// made would look like a loss.
	var pay PayoutTotals
	var payNote string
	if r.pay != nil {
		var perr error
		if pay, perr = r.pay.Payouts(ctx); perr != nil {
			// Carry on with no cover: the failure direction is more alarms,
			// never fewer. Losing the comparison altogether would be worse.
			pay = PayoutTotals{}
			payNote = "withdrawal totals unavailable (" + perr.Error() + "); no allowance made for pending payouts"
			r.log.Warn("ton reconcile: withdrawal totals unavailable", "err", perr)
		}
	}

	credited, err := r.cred.ChainCredited(ctx)
	if err != nil {
		return fail("ledger balance", err)
	}
	var overpaid int64
	if credited < 0 {
		// chain:ton only goes positive through withdrawals. With their totals
		// it can be explained: deposits = credited + sent, and that must not
		// be negative. Without them (or if it still is) it is a ledger bug.
		if r.pay == nil || payNote != "" || credited+pay.SentPayout < 0 {
			return fail("ledger balance", fmt.Errorf("chain:ton holds %d: it must only ever be drawn on", -credited))
		}
		overpaid = -credited
	}
	totals, err := r.st.TonDepositTotals(ctx)
	if err != nil {
		return fail("deposit totals", err)
	}
	cur, err := r.st.TonCursor(ctx, r.cfg.Account.Raw())
	if err != nil {
		return fail("cursor", err)
	}
	state, err := r.bal.AccountState(ctx, r.cfg.Account)
	if err != nil {
		return fail("on-chain balance", err)
	}

	res.OnChain, res.Credited, res.Unmatched = state.Balance, credited, totals.Unmatched
	res.ChainLT, res.CursorLT = state.LastLT, cur.LT
	// Every deposit and every approved payout cost the receiving or sending
	// wallet a network fee the ledger does not record.
	res.Tolerance = r.cfg.BaseTolerance + r.cfg.FeePerDeposit*(totals.Count+pay.SentCount)
	res.Difference = state.Balance - credited - totals.Unmatched
	if credited > state.Balance {
		res.Shortfall = credited - state.Balance
	}
	// A pending withdrawal's payout may already have left the address: the
	// operator sends first and approves after. That much of a gap is expected.
	// Anything beyond it - an operator paying out with no request behind it,
	// or a loss - is not covered.
	uncovered := res.Shortfall - pay.PendingPayout

	switch {
	case uncovered > res.Tolerance:
		res.Status = creatorv1.ReconcileShortfall
		res.Detail = fmt.Sprintf("the ledger has credited %d nanoton from the chain but the deposit address holds only %d", credited, state.Balance)
		if pay.PendingPayout > 0 {
			res.Detail += fmt.Sprintf(" (pending withdrawals explain at most %d of the %d gap)", pay.PendingPayout, res.Shortfall)
		}
		r.log.Error("TON RECONCILIATION SHORTFALL: the ledger owes more than the deposit address holds",
			"on_chain", state.Balance, "credited", credited, "shortfall", res.Shortfall,
			"pending_payouts", pay.PendingPayout, "tolerance", res.Tolerance, "account", res.Account)
	case res.Difference > res.Tolerance && state.LastLT > cur.LT:
		res.Status = creatorv1.ReconcileLagging
		res.Detail = "the chain has transactions the watcher has not read yet"
		r.log.Info("ton reconcile: watcher is behind the chain", "chain_lt", state.LastLT, "cursor_lt", cur.LT)
	case res.Difference > res.Tolerance:
		res.Status = creatorv1.ReconcileSurplus
		res.Detail = fmt.Sprintf("the address holds %d nanoton more than credited plus unmatched deposits explain", res.Difference)
		r.log.Warn("ton reconcile: unexplained surplus on the deposit address",
			"difference", res.Difference, "tolerance", res.Tolerance, "account", res.Account)
	default:
		res.Status = creatorv1.ReconcileOK
		if res.Shortfall > res.Tolerance && pay.PendingPayout > 0 {
			res.Detail = fmt.Sprintf("a gap of %d nanoton is covered by %d of pending withdrawals", res.Shortfall, pay.PendingPayout)
		}
	}
	if overpaid > 0 {
		// More has left the platform than the chain ever delivered. The only
		// source of such TON is balance minted by card or manual top-ups, which
		// a withdrawal turned into real money - the operator's approval covers
		// it, and this makes it visible.
		note := fmt.Sprintf("withdrawals have paid out %d nanoton more than the chain ever delivered", overpaid)
		r.log.Error("TON PAID OUT EXCEEDS TON RECEIVED: minted balance was withdrawn", "overpaid", overpaid,
			"sent_payout", pay.SentPayout, "account", res.Account)
		res.Detail = joinDetail(res.Detail, note)
	}
	res.Detail = joinDetail(res.Detail, payNote)
	if err := r.st.SaveTonReconciliation(ctx, res); err != nil {
		return res, fmt.Errorf("record: %w", err)
	}
	return res, nil
}

func joinDetail(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}
