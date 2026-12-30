package api

import (
	"context"
	"errors"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/subscription"
)

// requirements mirrors saga.requirements: what a plan needs from its host. The
// shop checks with exactly the rule the saga will place with, so a "yes" here
// cannot be a "no" a moment later for a reason the check knew about.
func (a *API) requirements(o catalog.Offer) placement.Requirements {
	req := placement.Requirements{
		Free: o.Plan.Free, Tags: o.Plan.ServerTags, Region: a.cfg.Region,
		MemoryMB: a.cfg.MemoryMB, ArtifactRef: o.Version.ArtifactRef,
	}
	if o.Plan.Region != "" {
		req.Region = o.Plan.Region
	}
	if o.Version.MemoryMB > 0 {
		req.MemoryMB = o.Version.MemoryMB
	}
	return req
}

func (a *API) silence() time.Duration {
	if a.cfg.MaxSilence > 0 {
		return a.cfg.MaxSilence
	}
	return time.Minute
}

// checkRoom refuses a new purchase when no server could host it, before any
// money is held (S4). The wording differs for the free pool.
func (a *API) checkRoom(ctx context.Context, o catalog.Offer) error {
	servers, err := a.store.Servers(ctx)
	if err != nil {
		return a.storeErr("purchase", err)
	}
	_, err = placement.Choose(servers, a.requirements(o), a.now(), a.silence())
	var none *placement.ErrNoCapacity
	switch {
	case err == nil:
		return nil
	case errors.As(err, &none):
		if o.Plan.Free {
			return because(CodeFailedPrecondition, creatorv1.ReasonNoCapacityFree,
				"the free servers are full right now; try again later")
		}
		return because(CodeFailedPrecondition, creatorv1.ReasonNoCapacity,
			"no server has room right now; try again later")
	}
	a.log.Error("capacity check failed", "err", err)
	return fault(CodeInternal, "purchase failed")
}

// checkUserLimit enforces a plan's per-user cap on live bots (S3).
func (a *API) checkUserLimit(ctx context.Context, user subscription.UserID, o catalog.Offer) error {
	if o.Plan.MaxPerUser == nil {
		return nil
	}
	n, err := a.store.LiveBotsOfPlan(ctx, user, o.Plan.ID)
	if err != nil {
		return a.storeErr("purchase", err)
	}
	if n >= *o.Plan.MaxPerUser {
		return because(CodeFailedPrecondition, creatorv1.ReasonLimitPerUser,
			"you already have the most bots this plan allows (%d)", *o.Plan.MaxPerUser)
	}
	return nil
}

func nonNilTags(t []string) []string {
	if t == nil {
		return []string{}
	}
	return t
}
