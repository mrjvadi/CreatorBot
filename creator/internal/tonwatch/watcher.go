package tonwatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// Outcomes recorded per transaction. Only Credited moves money.
const (
	OutcomePendingCredit = "pending_credit" // matched; the wallet credit is in flight
	OutcomeCredited      = "credited"
	OutcomeUnderpaid     = "underpaid"
	OutcomeNoMemo        = "no_memo"
	OutcomeUnknownMemo   = "unknown_memo"
	OutcomeAlreadyDone   = "already_decided"
	OutcomeBounced       = "bounced"
	OutcomeAborted       = "aborted"
	OutcomeWrongAsset    = "wrong_asset"
	OutcomePredates      = "predates_request"
	OutcomeNotFinal      = "not_final"
	OutcomeRefused       = "wallet_refused" // the wallet refused the credit for good
)

// Deposit is the record of one incoming transaction.
type Deposit struct {
	TxHash  string
	LT      int64
	UTime   int64
	Source  string
	Amount  int64 // nanoton
	Comment string
	TopupID int64 // 0 when no top-up was identified
	Outcome string
	Detail  string
}

// Cursor is how far the watcher has read: the lt and hash of the last
// transaction it finished with.
type Cursor struct {
	LT   int64
	Hash string
}

// Ledger is the watcher's persistence and its view of top-ups.
type Ledger interface {
	Cursor(ctx context.Context, account string) (Cursor, error)
	SetCursor(ctx context.Context, account string, c Cursor) error

	// RecordDeposit inserts d unless its hash is known. It returns the stored
	// row and whether this call created it.
	RecordDeposit(ctx context.Context, d Deposit) (stored Deposit, created bool, err error)
	ResolveDeposit(ctx context.Context, txHash, outcome, detail string) error

	// PendingCredits lists deposits left in pending_credit, oldest first.
	PendingCredits(ctx context.Context) ([]Deposit, error)
	TopupByID(ctx context.Context, id int64) (store.Topup, error)
	// TopupByMemo finds the top-up a canonical memo ("TP-XXXXXXXX" or a legacy "TP-<uuid>") names.
	TopupByMemo(ctx context.Context, memo string) (store.Topup, error)
	// AnnotateTopup sets the note of a still-pending top-up.
	AnnotateTopup(ctx context.Context, id int64, note string) error
}

// ErrDecided is what Approver returns when the top-up was no longer pending.
var ErrDecided = errors.New("tonwatch: top-up already decided")

// ErrRefused is what Approver returns when the wallet refused the credit for
// good; the top-up is pending again.
var ErrRefused = errors.New("tonwatch: wallet refused the credit")

// Approver approves a top-up through the same path the operator's approval
// takes: wallet credit with the top-up's own idempotency key, then the
// decision. It must return ErrDecided (wrapped is fine) for a top-up that is
// not pending.
type Approver interface {
	ApproveTopup(ctx context.Context, id int64, by, note string) (store.Topup, error)
}

// By is the name recorded as the decider of an automatic approval.
const By = "tonwatch"

// Config is the watcher's settings.
type Config struct {
	Account      Address
	PollEvery    time.Duration // between polls when all is well
	ConfirmAfter time.Duration // a transaction must be at least this old
	GiveUpAfter  time.Duration // a transaction not final after this long is recorded and skipped
	Skew         time.Duration // tolerated clock difference between the chain and the database
	PageSize     int
	MaxBackoff   time.Duration
}

func (c *Config) defaults() {
	if c.PollEvery <= 0 {
		c.PollEvery = 15 * time.Second
	}
	if c.GiveUpAfter <= 0 {
		c.GiveUpAfter = time.Hour
	}
	if c.Skew <= 0 {
		c.Skew = 2 * time.Minute
	}
	if c.PageSize <= 0 || c.PageSize > 100 {
		c.PageSize = 100
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = 5 * time.Minute
	}
}

// Watcher polls the chain and settles top-ups.
type Watcher struct {
	cfg    Config
	src    Source
	ledger Ledger
	appr   Approver
	now    func() time.Time
	log    *slog.Logger

	// sleep waits d or until ctx ends; tests replace it.
	sleep func(ctx context.Context, d time.Duration) error
}

// New builds a watcher.
func New(cfg Config, src Source, l Ledger, a Approver, now func() time.Time, log *slog.Logger) (*Watcher, error) {
	if src == nil || l == nil || a == nil || now == nil || log == nil {
		return nil, fmt.Errorf("tonwatch: source, ledger, approver, clock and logger are required")
	}
	cfg.defaults()
	return &Watcher{cfg: cfg, src: src, ledger: l, appr: a, now: now, log: log, sleep: sleepCtx}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run polls until ctx ends. A failed poll doubles the wait (with jitter) up to
// MaxBackoff; a 429 waits at least as long as the server asks.
func (w *Watcher) Run(ctx context.Context) {
	failures := 0
	for {
		wait := w.cfg.PollEvery
		if err := w.Poll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			wait = Backoff(w.cfg.PollEvery, w.cfg.MaxBackoff, failures)
			var ae *APIError
			if errors.As(err, &ae) && ae.RetryAfter > wait {
				wait = ae.RetryAfter
			}
			w.log.Error("ton deposit poll failed", "err", err, "failures", failures, "retry_in", wait.String())
		} else {
			failures = 0
		}
		if w.sleep(ctx, wait) != nil {
			return
		}
	}
}

// Backoff is base*2^(failures-1), capped at max, with up to 20% jitter added.
func Backoff(base, max time.Duration, failures int) time.Duration {
	d := base
	for i := 1; i < failures && d < max; i++ {
		d *= 2
	}
	if d > max {
		d = max
	}
	return d + time.Duration(rand.Int64N(int64(d)/5+1))
}

// Poll reads and settles every final transaction after the cursor. It stops
// at the first one that is not yet final (order matters: the cursor is a
// single position) and at the first error, leaving the cursor where it was.
func (w *Watcher) Poll(ctx context.Context) error {
	acct := w.cfg.Account.Raw()
	if err := w.resume(ctx); err != nil {
		return err
	}
	cur, err := w.ledger.Cursor(ctx, acct)
	if err != nil {
		return fmt.Errorf("read cursor: %w", err)
	}
	for {
		txs, err := w.src.Transactions(ctx, w.cfg.Account, cur.LT+1, w.cfg.PageSize)
		if err != nil {
			return err
		}
		for _, tx := range txs {
			if tx.LT <= cur.LT {
				continue // the API ignored start_lt; never go backwards
			}
			ready, err := w.ready(ctx, tx)
			if err != nil {
				return err
			}
			if !ready {
				return nil
			}
			if err := w.settle(ctx, tx); err != nil {
				return fmt.Errorf("tx %s: %w", tx.Hash, err)
			}
			cur = Cursor{LT: tx.LT, Hash: tx.Hash}
			if err := w.ledger.SetCursor(ctx, acct, cur); err != nil {
				return fmt.Errorf("save cursor: %w", err)
			}
		}
		if len(txs) < w.cfg.PageSize {
			return nil
		}
	}
}

// resume finishes credits an earlier run started and did not complete. It
// does not depend on the API still serving the transaction.
func (w *Watcher) resume(ctx context.Context) error {
	pending, err := w.ledger.PendingCredits(ctx)
	if err != nil {
		return fmt.Errorf("resume: %w", err)
	}
	for _, d := range pending {
		t, err := w.ledger.TopupByID(ctx, d.TopupID)
		if err != nil {
			return fmt.Errorf("resume tx %s: %w", d.TxHash, err)
		}
		if err := w.credit(ctx, t, d); err != nil {
			return fmt.Errorf("resume tx %s: %w", d.TxHash, err)
		}
	}
	return nil
}

// ready reports whether tx may be acted on. A transaction that stays non-final
// past GiveUpAfter is recorded and passed over, so one stuck row cannot block
// every payment behind it.
func (w *Watcher) ready(ctx context.Context, tx Tx) (bool, error) {
	age := w.now().Sub(time.Unix(tx.Now, 0))
	final := tx.Finality == "" || tx.Finality == "finalized"
	if final && age >= w.cfg.ConfirmAfter {
		return true, nil
	}
	if age >= w.cfg.GiveUpAfter {
		w.log.Warn("ton transaction never became final; skipping it", "tx", tx.Hash, "finality", tx.Finality)
		if tx.In != nil && tx.In.Source != "" {
			d := w.deposit(tx)
			d.Outcome, d.Detail = OutcomeNotFinal, "not final after "+w.cfg.GiveUpAfter.String()
			if _, _, err := w.ledger.RecordDeposit(ctx, d); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	return false, nil
}

func (w *Watcher) deposit(tx Tx) Deposit {
	d := Deposit{TxHash: tx.Hash, LT: tx.LT, UTime: tx.Now}
	if tx.In != nil {
		d.Source, d.Amount = tx.In.Source, tx.In.Value
		d.Comment = tx.In.Comment
	}
	return d
}

// settle classifies one transaction and, only for an exact match, credits.
func (w *Watcher) settle(ctx context.Context, tx Tx) error {
	in := tx.In
	if in == nil || in.Source == "" || in.Value <= 0 {
		return nil // not a deposit: our own outgoing message, a tick-tock, an empty message
	}
	if dst, err := ParseAddress(in.Destination); err != nil || !dst.Equal(w.cfg.Account) {
		return nil // not addressed to the deposit account; the API should never send this
	}
	d := w.deposit(tx)
	record := func(outcome, detail string) error {
		d.Outcome, d.Detail = outcome, detail
		_, created, err := w.ledger.RecordDeposit(ctx, d)
		if err != nil {
			return err
		}
		if created {
			w.log.Warn("ton deposit not credited automatically", "tx", tx.Hash, "outcome", outcome, "topup", d.TopupID, "nanoton", d.Amount)
		}
		return nil
	}

	switch {
	case in.Bounced:
		return record(OutcomeBounced, "bounced message; funds were returned, never credited")
	case tx.Aborted:
		return record(OutcomeAborted, "the transaction failed on chain")
	case !in.HasComment || strings.TrimSpace(in.Comment) == "":
		return record(OutcomeNoMemo, "no text comment")
	}
	t, found, err := w.findTopup(ctx, in.Comment)
	if err != nil {
		return err
	}
	if !found {
		return record(OutcomeUnknownMemo, "no top-up has the memo this comment names")
	}
	d.TopupID = t.ID

	// settleAs records a final outcome for a transaction that is not a clean
	// match. If an earlier attempt left the row half done (pending_credit),
	// finish that credit instead: the hash is the key, the first word wins.
	settleAs := func(outcome, detail string) error {
		d.Outcome, d.Detail = outcome, detail
		stored, created, err := w.ledger.RecordDeposit(ctx, d)
		if err != nil {
			return err
		}
		if !created {
			if stored.Outcome == OutcomePendingCredit {
				return w.credit(ctx, t, d)
			}
			return nil
		}
		w.log.Warn("ton deposit not credited automatically", "tx", tx.Hash, "outcome", outcome, "topup", t.ID, "nanoton", d.Amount)
		return nil
	}
	switch {
	case t.State != store.TopupPending:
		return settleAs(OutcomeAlreadyDone, "top-up is "+t.State)
	case t.Amount.Asset() != moneyv1.AssetTON:
		return settleAs(OutcomeWrongAsset, "top-up is in "+string(t.Amount.Asset()))
	case time.Unix(tx.Now, 0).Before(t.CreatedAt.Add(-w.cfg.Skew)):
		return settleAs(OutcomePredates, "transfer is older than the request")
	case in.Value < t.Amount.Minor():
		note := fmt.Sprintf("ton: underpaid, received %d of %d nanoton in tx %s; not credited", in.Value, t.Amount.Minor(), tx.Hash)
		if err := w.ledger.AnnotateTopup(ctx, t.ID, note); err != nil {
			return err
		}
		return settleAs(OutcomeUnderpaid, fmt.Sprintf("received %d of %d nanoton", in.Value, t.Amount.Minor()))
	}

	// A clean match: claim the hash first, then pay. The claim is the
	// idempotency guard; the wallet's keyed transfer is the second.
	d.Outcome, d.Detail = OutcomePendingCredit, ""
	stored, created, err := w.ledger.RecordDeposit(ctx, d)
	if errors.Is(err, store.ErrConflict) {
		return settleAs(OutcomeAlreadyDone, "another transaction is already paying this top-up")
	}
	if err != nil {
		return err
	}
	if !created && stored.Outcome != OutcomePendingCredit {
		return nil // seen and finished before
	}
	return w.credit(ctx, t, d)
}

// credit approves the requested amount through the shared approval path. The
// transfer key is derived from the top-up id, so a retry cannot pay twice.
func (w *Watcher) credit(ctx context.Context, t store.Topup, d Deposit) error {
	note := "ton tx " + d.TxHash
	detail := fmt.Sprintf("received %d nanoton for %d requested", d.Amount, t.Amount.Minor())
	if d.Amount > t.Amount.Minor() {
		note += fmt.Sprintf("; overpaid by %d nanoton, only the requested amount is credited", d.Amount-t.Amount.Minor())
		detail += "; overpaid, excess not credited"
	}
	done, err := w.appr.ApproveTopup(ctx, t.ID, By, note)
	switch {
	case err == nil:
		w.log.Info("ton deposit credited", "tx", d.TxHash, "topup", t.ID, "nanoton", d.Amount)
		return w.ledger.ResolveDeposit(ctx, d.TxHash, OutcomeCredited, detail)
	case errors.Is(err, ErrRefused):
		w.log.Error("ton deposit: the wallet refused the credit; the request is pending again for an operator", "tx", d.TxHash, "topup", t.ID)
		return w.ledger.ResolveDeposit(ctx, d.TxHash, OutcomeRefused, "the wallet refused the credit; request is pending")
	case errors.Is(err, ErrDecided):
		// Ours from an earlier attempt that died before it wrote the row?
		if done.DecidedBy == By && done.State == store.TopupApproved && strings.Contains(done.Note, d.TxHash) {
			return w.ledger.ResolveDeposit(ctx, d.TxHash, OutcomeCredited, detail)
		}
		w.log.Warn("ton deposit for a top-up that was already decided", "tx", d.TxHash, "topup", t.ID)
		return w.ledger.ResolveDeposit(ctx, d.TxHash, OutcomeAlreadyDone, "top-up was decided by someone else")
	default:
		return err // transient: the row stays pending_credit and the next poll resumes it
	}
}

// findTopup resolves a transfer comment to a top-up. The legacy "TP-<uuid>"
// shape is tried first and must be the whole comment. Otherwise every short
// memo the comment could name is looked up; if more than one distinct top-up
// matches, the comment is ambiguous and nothing is credited.
func (w *Watcher) findTopup(ctx context.Context, comment string) (store.Topup, bool, error) {
	if memo, ok := ParseMemo(comment); ok {
		t, err := w.ledger.TopupByMemo(ctx, memo)
		if errors.Is(err, store.ErrNotFound) {
			return store.Topup{}, false, nil
		}
		return t, err == nil, err
	}
	var hit store.Topup
	found := false
	for _, memo := range Candidates(comment) {
		t, err := w.ledger.TopupByMemo(ctx, memo)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return store.Topup{}, false, err
		}
		if found && hit.ID != t.ID {
			return store.Topup{}, false, nil
		}
		hit, found = t, true
	}
	return hit, found, nil
}
