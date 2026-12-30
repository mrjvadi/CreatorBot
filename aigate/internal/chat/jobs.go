package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mrjvadi/aigate/internal/store"
)

const (
	// abandonedAfter is past any live call: a key still pending then belongs to
	// a process that died.
	abandonedAfter = 3 * time.Minute
	keepCounters   = time.Hour
)

// Sweep ends what crashes left behind, settles due holds and checks that
// captures equal the ledger.
func (s *Service) Sweep(ctx context.Context) error {
	return errors.Join(s.loseAbandoned(ctx), s.Keeper.Sweep(ctx), s.reconcile(ctx),
		s.Store.Prune(ctx, s.Now().Add(-keepCounters)))
}

// loseAbandoned charges nothing for them and books the reserved cost as the
// platform's loss.
func (s *Service) loseAbandoned(ctx context.Context) error {
	stale, err := s.Store.StalePending(ctx, s.Now().Add(-abandonedAfter))
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range stale {
		_, err := s.Store.Settle(ctx, store.Settlement{Instance: r.Instance, Key: r.Key, Kind: store.KindLost,
			CostUnknown: true, Now: s.Now()})
		if err != nil && !errors.Is(err, store.ErrNotPending) {
			failed = append(failed, err)
			continue
		}
		s.Log.Warn("abandoned call booked as lost", "instance", r.Instance)
	}
	return errors.Join(failed...)
}

func (s *Service) reconcile(ctx context.Context) error {
	n, err := s.Store.Mismatches(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("reconcile: %d holds disagree with the ledger", n)
	}
	return nil
}
