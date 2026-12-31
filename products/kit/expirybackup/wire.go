package expirybackup

import (
	"context"
	"time"

	"github.com/mrjvadi/products/kit/plantype"
)

// WirePlan connects the engine to the dynamic entitlement and returns a
// stop function. OnChange alone is not enough: the resolver fires it
// only on a flip, so a failed backup/restore would never be retried.
// WirePlan therefore also reconciles periodically against the current
// effective plan (Resolver.Plan), which retries pending work until it
// succeeds and surfaces expiry flips the event missed. Platform wiring
// calls this once per instance, next to Resolver.Watch; GuardStop must
// be checked by the stop/delete path before the instance stops.
func WirePlan(ctx context.Context, resolver *plantype.Resolver, engine *Engine) context.CancelFunc {
	ctx, cancel := context.WithCancel(ctx)
	if resolver == nil || engine == nil {
		return cancel
	}
	apply := func(plan string) {
		c, done := context.WithTimeout(ctx, 2*time.Minute)
		defer done()
		if _, err := engine.HandlePlan(c, plan); err != nil {
			engine.report("expiry_plan_flip.failed", Manifest{
				InstanceID: engine.InstanceID, Bot: engine.Bot, Reason: ReasonExpiry,
			})
		}
	}
	resolver.OnChange = func(t plantype.Type) { apply(string(t)) }
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				apply(resolver.Plan()) // retry pending, surface missed flip
			}
		}
	}()
	return cancel
}
