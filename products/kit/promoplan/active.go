package promoplan

import (
	"context"
	"sort"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/schedule"
)

// Active is the ad buttons to show at now. Each unexpired plan first yields
// the buttons that are inside their schedule, best first, at most the smaller
// of max (this bot's own setting) and the plan's own cap (the promo bot's
// setting, when it sets one); the plans are then merged, one button per chat
// (the highest priority wins, then the lower id), ordered by priority (high
// first) then id, at most max. It reads memory only and never fails: no plan,
// no ads.
func (p *Puller) Active(_ context.Context, now time.Time, max int) []linkv1.PlanButton {
	if max <= 0 {
		return nil
	}
	p.mu.RLock()
	var all []linkv1.PlanButton
	for _, s := range p.plans {
		if s.ValidUntil.After(now) {
			all = append(all, s.activeAt(now, max)...)
		}
	}
	p.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool { return before(all[i], all[j]) })
	out := all[:0]
	seen := map[int64]bool{}
	for _, b := range all {
		if b.ChatID != 0 && seen[b.ChatID] {
			continue
		}
		seen[b.ChatID] = true
		if out = append(out, b); len(out) == max {
			break
		}
	}
	return out
}

// activeAt is this plan's buttons inside their schedule at now, best first,
// capped by max and by the plan's own cap.
func (s Stored) activeAt(now time.Time, max int) []linkv1.PlanButton {
	if s.MaxButtons > 0 && s.MaxButtons < max {
		max = s.MaxButtons
	}
	var on []linkv1.PlanButton
	for _, b := range s.Buttons {
		if schedule.Active(b.Windows, b.StartsAt, b.EndsAt, now) {
			on = append(on, b)
		}
	}
	sort.Slice(on, func(i, j int) bool { return before(on[i], on[j]) })
	if len(on) > max {
		on = on[:max]
	}
	return on
}

func before(a, b linkv1.PlanButton) bool {
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	return a.ID < b.ID
}
