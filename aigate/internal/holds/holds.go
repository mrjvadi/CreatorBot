// Package holds keeps a payer's money reserved in steps: one wallet hold covers
// many small calls, is captured for what they used once nearly spent or old,
// and the rest goes back.
//
// The wallet's holds do not expire and can be captured only once, so the age
// limit here is aigate's own rule: a hold takes no new call after MaxAge and is
// settled as soon as the calls in it have finished.
package holds

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mrjvadi/aigate/internal/platform"
	"github.com/mrjvadi/aigate/internal/store"
)

// Wallet is what the keeper asks of the wallet. Calls are idempotent per id.
type Wallet interface {
	Hold(ctx context.Context, id, payer string, nano int64) error
	Capture(ctx context.Context, id string, nano int64) error
	Release(ctx context.Context, id string) error
}

// Store is the keeper's record.
type Store interface {
	StartHold(ctx context.Context, h store.Hold, now time.Time) error
	HoldOpened(ctx context.Context, id string) error
	HoldVoid(ctx context.Context, id string) error
	HoldClosed(ctx context.Context, id string, captured int64) error
	CloseDue(ctx context.Context, d store.Due) ([]store.Hold, error)
	StaleOpening(ctx context.Context, before time.Time) ([]store.Hold, error)
}

// openingGrace is how long a hold may wait for the wallet's answer before the
// sweeper gives it up.
const openingGrace = 2 * time.Minute

// Keeper opens and settles holds.
type Keeper struct {
	Store  Store
	Wallet Wallet
	// Step is the usual size of a hold, nano-TON.
	Step   int64
	MaxAge time.Duration
	Now    func() time.Time
	Log    *slog.Logger
}

// Open reserves room for at least need. Idle holds that cannot take it are
// spent: they are captured first, which also gives back what they did not use.
// The new hold is a whole step, or exactly need when the balance does not cover
// a step.
func (k *Keeper) Open(ctx context.Context, payer string, need int64) error {
	spent := store.Due{Payer: payer, OpenedBy: k.Now().Add(-k.MaxAge), Room: need}
	if err := k.close(ctx, spent); err != nil {
		return err
	}
	err := k.place(ctx, payer, max(k.Step, need))
	if !errors.Is(err, platform.ErrInsufficient) || need >= k.Step {
		return err
	}
	return k.place(ctx, payer, need)
}

func (k *Keeper) place(ctx context.Context, payer string, amount int64) error {
	id, err := newID()
	if err != nil {
		return err
	}
	if err := k.Store.StartHold(ctx, store.Hold{ID: id, Payer: payer, Amount: amount}, k.Now()); err != nil {
		return err
	}
	err = k.Wallet.Hold(ctx, id, payer, amount)
	switch {
	case err == nil:
		return k.Store.HoldOpened(ctx, id)
	case errors.Is(err, platform.ErrInsufficient):
		if voidErr := k.Store.HoldVoid(ctx, id); voidErr != nil {
			return voidErr
		}
	}
	// Any other failure leaves the row as "opening": the hold may exist, and
	// the sweeper releases it.
	return err
}

// Sweep releases abandoned holds and captures the due ones.
func (k *Keeper) Sweep(ctx context.Context) error {
	stale, err := k.Store.StaleOpening(ctx, k.Now().Add(-openingGrace))
	if err != nil {
		return err
	}
	var failed []error
	for _, h := range stale {
		if err := k.Wallet.Release(ctx, h.ID); err != nil {
			failed = append(failed, fmt.Errorf("release abandoned hold %s: %w", h.ID, err))
			continue
		}
		failed = append(failed, k.Store.HoldVoid(ctx, h.ID))
	}
	failed = append(failed, k.close(ctx, store.Due{OpenedBy: k.Now().Add(-k.MaxAge)}))
	return errors.Join(failed...)
}

// close settles every due hold. One that the wallet does not answer for stays
// "closing" and is tried again with the same amount and key.
func (k *Keeper) close(ctx context.Context, d store.Due) error {
	due, err := k.Store.CloseDue(ctx, d)
	if err != nil {
		return err
	}
	var failed []error
	for _, h := range due {
		if err := k.settle(ctx, h); err != nil {
			k.Log.Error("hold not settled, will retry", "hold", h.ID, "err", err)
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

func (k *Keeper) settle(ctx context.Context, h store.Hold) error {
	var err error
	if h.Used == 0 {
		err = k.Wallet.Release(ctx, h.ID)
	} else {
		err = k.Wallet.Capture(ctx, h.ID, h.Used)
	}
	if err != nil {
		return fmt.Errorf("settle hold: %w", err)
	}
	return k.Store.HoldClosed(ctx, h.ID, h.Used)
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("hold id: %w", err)
	}
	return "ai-" + hex.EncodeToString(b), nil
}
