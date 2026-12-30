package outgoing

import (
	"context"
	"fmt"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
)

// strayAfter is how long a tie without an instance is kept: longer than any
// purchase stays unfinished.
const strayAfter = 24 * time.Hour

// Tick ties and moves bots, then changes at most one running container, so a
// switch restarts the fleet one bot at a time.
func (s *Service) Tick(ctx context.Context) error {
	on, err := s.store.RequestsOutOn(ctx)
	if err != nil {
		return err
	}
	edges, err := s.store.OutgoingEdges(ctx)
	if err != nil {
		return err
	}
	bots, err := s.store.OutgoingBots(ctx, s.cfg.Products)
	if err != nil {
		return err
	}
	if err := s.store.DropStrayTies(ctx, s.cfg.Now().Add(-strayAfter)); err != nil {
		return err
	}
	if err := s.tie(ctx, on, edges, bots); err != nil {
		return err
	}
	return s.apply(ctx, on, bots)
}

// tie gives every bot that should have an edge one, moves the ones whose edge
// is lost and forgets the ties that are no longer needed.
func (s *Service) tie(ctx context.Context, on bool, edges []Edge, bots []Bot) error {
	now, count := s.cfg.Now(), load(bots)
	for i := range bots {
		b := &bots[i]
		wanted := !b.Removed && s.wanted(on, b.Product, b.Version)
		var to string
		switch {
		case !wanted && b.Tied && (b.Removed || b.Egress == ""):
			if err := s.store.Untie(ctx, b.Instance); err != nil {
				return err
			}
			b.Tied = false
			continue
		case wanted && (!b.Tied || b.Edge == ""):
			to = Choose(edges, count, now)
			if b.Tied && to == "" {
				continue
			}
		case b.Tied && !b.Removed:
			if to = Move(Exit{Instance: b.Instance, Edge: b.Edge, Stay: b.Stay}, edges, count, now); to == "" {
				continue
			}
			s.log.Info("bot moved to another edge", "instance", b.Instance, "from", b.Edge, "to", to)
		default:
			continue
		}
		if err := s.store.Tie(ctx, b.Instance, to); err != nil {
			return err
		}
		count[b.Edge]--
		count[to]++
		b.Tied, b.Edge = true, to
	}
	return nil
}

func (s *Service) apply(ctx context.Context, on bool, bots []Bot) error {
	for _, b := range bots {
		if b.Removed || !b.Running || b.Server == "" {
			continue
		}
		want, err := s.mark(on, b)
		if err != nil {
			return err
		}
		if want == b.Egress || !s.due(b.Instance) {
			continue
		}
		e := agentv1.Egress{}
		if want != "" {
			if e, err = s.egress(b.Instance); err != nil {
				return err
			}
		}
		public := ""
		if b.Host != "" {
			public = s.cfg.PublicURL(b.Host)
		}
		key := fmt.Sprintf("egress:%s:%s:%d", b.Instance, want, s.cfg.Now().Unix())
		if err := s.agents.ReconfigureEgress(ctx, key, b.Server, b.Instance, public, e); err != nil {
			s.log.Warn("egress change not accepted; it is sent again later", "instance", b.Instance, "err", err)
		}
		return nil
	}
	return nil
}

// due reports whether a change may be sent to this instance now, and records
// that it is.
func (s *Service) due(instance string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	if now.Sub(s.sent[instance]) < resendAfter {
		return false
	}
	s.sent[instance] = now
	return true
}
