package chat

import (
	"context"
	"errors"

	"github.com/mrjvadi/aigate/internal/platform"
	"github.com/mrjvadi/aigate/internal/store"
)

// claimTries bounds how often a call opens a hold that another replica's calls
// take before it can.
const claimTries = 3

// claim reserves the key and the money, opening a hold when none has room.
func (s *Service) claim(ctx context.Context, j *job) error {
	err := s.tryClaim(ctx, j)
	if !errors.Is(err, store.ErrNoHold) {
		return err
	}
	defer s.opening.lock(j.payer)()
	err = s.tryClaim(ctx, j)
	for i := 0; i < claimTries && errors.Is(err, store.ErrNoHold); i++ {
		openErr := s.Keeper.Open(ctx, j.payer, j.maxPrice)
		if openErr != nil && !errors.Is(openErr, platform.ErrInsufficient) {
			return openErr
		}
		// Without funds for a new hold another one may still have room.
		if err = s.tryClaim(ctx, j); errors.Is(err, store.ErrNoHold) && openErr != nil {
			return openErr
		}
	}
	return err
}

func (s *Service) tryClaim(ctx context.Context, j *job) error {
	now := s.Now()
	return s.Store.Claim(ctx, store.Claim{
		Instance: j.req.Instance, Key: j.req.Key, Payer: j.payer, Model: j.model.Alias, Fingerprint: j.fingerprint,
		Price: j.maxPrice, Cost: j.maxCost, Rate: j.terms.RateNanoUSDPerTON, MarkupBP: j.terms.MarkupBP,
		Now: now, HoldAfter: now.Add(-s.HoldAge), PerMinute: j.settings.RequestsPerMinute,
		Ceiling: j.settings.PlatformDayCeilingNanoUSD, DailyLimit: j.dailyLimit,
	})
}
