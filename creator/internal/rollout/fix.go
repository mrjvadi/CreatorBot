package rollout

import (
	"context"
	"slices"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/versionpolicy"
)

// The automatic installation of bug fixes (UPGRADE-CHOICE.md R10-R16). The
// store makes and refills the rollouts; this file paces that and decides when
// one of their items may start.

// DefaultFixEvery and DefaultFixBatch are the catch-up's pace and the size of
// the batches after the first bot.
const (
	DefaultFixEvery = 30 * time.Second
	DefaultFixBatch = 5
)

// planFixes creates the rollout of every new fix and adds the bots that became
// eligible to the existing ones, at most once every FixEvery.
func (r *Runner) planFixes(ctx context.Context) error {
	now := r.now()
	if !r.lastPlan.IsZero() && r.cfg.FixEvery > 0 && now.Sub(r.lastPlan) < r.cfg.FixEvery {
		return nil
	}
	n, err := r.st.PlanFixes(ctx, store.FixPlan{
		MaxSilence: r.cfg.MaxSilence, Batch: r.cfg.FixBatch, Operators: r.cfg.OperatorUsers,
	}, now)
	if err != nil {
		return err
	}
	r.lastPlan = now
	if n > 0 {
		r.log.Info("bots queued for a fix", "count", n)
	}
	return nil
}

// decideFix is Decide for an item of a fix rollout. A bot whose server is not
// ready is skipped, not waited for: the catch-up adds it again once it is, so
// one quiet server never keeps the product's next fix waiting.
func (r *Runner) decideFix(now time.Time, c store.Candidate) store.Decision {
	skip := func(reason string) store.Decision { return store.Decision{Action: store.ActSkip, Reason: reason} }
	wait := func(reason string) store.Decision { return store.Decision{Action: store.ActWait, Reason: reason} }
	switch {
	case !versionpolicy.Covers(c.TargetLabel, c.RunningLabel), c.MovedAway, c.BelowFloor:
		return skip(creatorv1.ItemReasonSuperseded)
	case !c.AutoFixes:
		return wait(creatorv1.ItemReasonAutoFixesOff)
	case c.Busy:
		return store.Decision{Action: store.ActHold}
	case c.Server == "" || c.ServerLastSeen.IsZero() || now.Sub(c.ServerLastSeen) > r.cfg.MaxSilence:
		return skip(creatorv1.ItemReasonWaitingServer)
	case !slices.Contains(c.ServerImages, c.ToArtifact):
		return skip(creatorv1.ItemReasonWaitingImage)
	case c.Migrates && c.Migration == "failed":
		return store.Decision{Action: store.ActFail, Reason: creatorv1.ItemReasonMigrationFailed}
	case c.Migrates && c.Migration != "succeeded":
		return wait(creatorv1.ItemReasonWaitingMigration)
	}
	return store.Decision{Action: store.ActClaim}
}
