package domains

import (
	"context"
	"fmt"
	"time"
)

// Unnamed is a live instance that has no default host under the bots domain:
// it was made while the feature was off, or the domain has changed since. Seed is what its slug is derived from, the purchase that
// made it.
type Unnamed struct {
	Instance, Seed string
}

// Backfiller is the storage Backfill needs.
type Backfiller interface {
	// Unnamed lists live instances without a default host under botsDomain,
	// oldest first.
	Unnamed(ctx context.Context, products Products, botsDomain string, limit int) ([]Unnamed, error)
	// AddDefault records host as the instance's default one, in place of one
	// under another domain, and tells the agent about a changed address. It
	// does nothing for a removed instance.
	AddDefault(ctx context.Context, instance, host string, at time.Time) error
}

// Backfill gives the default host to instances made before the feature was
// switched on (or moves it to a changed domain), a few per pass: taking the new address restarts the bot's
// container, and they must not all restart together. It returns how many it
// named and does nothing once there is none left.
func (s *Service) Backfill(ctx context.Context) (int, error) {
	base := s.zone().BotsDomain
	if base == "" || len(s.cfg.Salt) == 0 {
		return 0, nil
	}
	missing, err := s.store.Unnamed(ctx, s.cfg.Products, base, s.cfg.BackfillBatch)
	if err != nil {
		return 0, err
	}
	for i, u := range missing {
		host := DefaultHost(s.cfg.Salt, u.Seed, base)
		if err := s.store.AddDefault(ctx, u.Instance, host, s.now()); err != nil {
			return i, fmt.Errorf("domains: default host for instance %q: %w", u.Instance, err)
		}
		s.log.Info("default address given to an existing bot", "instance", u.Instance, "host", host)
	}
	return len(missing), nil
}
