// Package tokenswap carries «تعویض ربات» (the owner runs their bot under
// another Telegram token) from a recorded intent to its end.
//
// What makes it safe is not in this package, it is the order of things:
//
//  1. The change is a row (token_swaps) with the new settings sealed, written
//     before the agent hears of it. A creatord that dies afterwards loses
//     nothing: the next pass sends the same key again.
//  2. The agent does the dangerous part with the machinery of an upgrade
//     (agentmanager UPGRADE.md): intent journaled, old container stopped and
//     kept aside, new container made from the same image with the new
//     PRODUCT_SETTINGS, watched until healthy for the whole window; if it is
//     not, the old container, whose environment was never touched, starts
//     again. A crash of the agent at any call is recovered from the engine.
//  3. Creator's stored settings and the instance's username change ONLY when
//     the agent reports "succeeded" (store.FinishSwap, one transaction).
//     Every other ending leaves them as they were, which is what the agent
//     has put back. So creator never has a "new" token on record that the
//     running bot does not use, and never loses the old one.
//  4. Silence is not a verdict. A change nobody reported on keeps being sent
//     (same key) and asked about; only the agent's word, or its definitive
//     refusal (nothing was changed), ends it. The one thing that ends it
//     without the agent is the instance being removed.
//
// Nothing here prints, logs or returns a token.
package tokenswap

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// Store is the storage the runner needs; *store.Store is one.
type Store interface {
	OpenSwaps(ctx context.Context, limit int) ([]store.OpenSwap, error)
	SwapSent(ctx context.Context, id string, now time.Time) error
	SetSwapPhase(ctx context.Context, id, phase string) error
	FinishSwap(ctx context.Context, id string, res store.SwapResult, now time.Time) (bool, error)
}

// Agent is what the runner asks of the agents; agentclient.Client is one.
type Agent interface {
	UpgradeSettings(ctx context.Context, serverID, key, instanceID, artifactRef, version string, settings json.RawMessage) (agentv1.UpgradeReply, error)
	UpgradeStatus(ctx context.Context, serverID, instanceID string) (*agentv1.UpgradeStatus, error)
}

// Reasons creator itself gives (the agent's own words, such as "unhealthy" or
// "config_invalid", pass through as they are).
const (
	ReasonInstanceGone       = "instance_gone"
	ReasonSettingsUnreadable = "settings_unreadable"
	ReasonRefused            = "refused"
	ReasonImageNotPresent    = "image_not_present"
)

// Config tunes the runner.
type Config struct {
	// Resend is how long a sent command may go without a report before it is
	// sent again (same key). Default 30s.
	Resend time.Duration
	// Ask is how long after the first send the runner also asks the agent
	// directly, in case the heartbeat that carried the ending was missed.
	// Default 2m.
	Ask time.Duration
}

// Runner is the loop.
type Runner struct {
	st  Store
	ag  Agent
	now func() time.Time
	cfg Config
	log *slog.Logger
}

// New builds a runner.
func New(st Store, ag Agent, now func() time.Time, cfg Config, log *slog.Logger) (*Runner, error) {
	if st == nil || ag == nil || now == nil {
		return nil, errors.New("tokenswap: a store, an agent client and a clock are required")
	}
	if cfg.Resend <= 0 {
		cfg.Resend = 30 * time.Second
	}
	if cfg.Ask <= 0 {
		cfg.Ask = 2 * time.Minute
	}
	if log == nil {
		log = slog.Default()
	}
	return &Runner{st: st, ag: ag, now: now, cfg: cfg, log: log}, nil
}

// Tick is one pass over the changes in flight. It returns the first storage
// error; a command that could not be delivered is not one.
func (r *Runner) Tick(ctx context.Context) error {
	open, err := r.st.OpenSwaps(ctx, 200)
	if err != nil {
		return err
	}
	for _, o := range open {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.one(ctx, o); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) one(ctx context.Context, o store.OpenSwap) error {
	key := store.SwapAgentKey(o.ID)
	now := r.now()
	// A teardown wins over a change, wherever the change is.
	if o.Desired == "removed" {
		return r.finish(ctx, o, creatorv1.TokenFailed, ReasonInstanceGone)
	}
	if len(o.Settings) == 0 {
		return r.finish(ctx, o, creatorv1.TokenFailed, ReasonSettingsUnreadable)
	}
	if o.ReportKey == key {
		return r.apply(ctx, o, agentv1.UpgradePhase(o.ReportPhase), agentv1.UpgradeOutcome(o.ReportOutcome), o.ReportReason)
	}
	if !o.Sent {
		return r.send(ctx, o, key)
	}
	if now.Sub(o.StartedAt) > r.cfg.Ask {
		// The heartbeat may have been missed, or overwritten by a later
		// upgrade's report: ask the agent about this instance directly.
		if st, err := r.ag.UpgradeStatus(ctx, o.Server, o.Instance); err == nil && st != nil && st.Key == key {
			return r.apply(ctx, o, st.Phase, st.Outcome, st.Reason)
		}
	}
	if now.Sub(o.LastSentAt) > r.cfg.Resend {
		return r.send(ctx, o, key)
	}
	return nil
}

func (r *Runner) send(ctx context.Context, o store.OpenSwap, key string) error {
	rep, err := r.ag.UpgradeSettings(ctx, o.Server, key, o.Instance, o.ArtifactRef, o.Version, json.RawMessage(o.Settings))
	if err != nil {
		switch errorsv1.CodeOf(err) {
		case errorsv1.CodeUnavailable, errorsv1.CodeDeadlineExceeded, errorsv1.CodeInternal, errorsv1.CodeResourceExhausted, errorsv1.CodeConflict:
			r.log.Warn("token change not delivered; will be sent again", "swap", o.ID, "instance", o.Instance, "server", o.Server)
			return nil
		}
		switch reason := errorsv1.Reason(err); reason {
		case agentv1.ReasonUpgradeInProgress, agentv1.ReasonReconfigureInProgress:
			// Another change of this instance is running at the agent; wait.
			return r.st.SwapSent(ctx, o.ID, r.now())
		case agentv1.ReasonInstanceGone:
			return r.finish(ctx, o, creatorv1.TokenFailed, ReasonInstanceGone)
		case agentv1.ReasonImageNotPresent:
			return r.finish(ctx, o, creatorv1.TokenFailed, ReasonImageNotPresent)
		}
		// A definitive refusal: the agent journals before it touches anything,
		// so nothing changed.
		r.log.Warn("token change refused by the agent", "swap", o.ID, "instance", o.Instance, "reason", errorsv1.Reason(err))
		return r.finish(ctx, o, creatorv1.TokenFailed, ReasonRefused)
	}
	if err := r.st.SwapSent(ctx, o.ID, r.now()); err != nil {
		return err
	}
	if rep.AlreadyCurrent {
		// The running container already has exactly these settings (the change
		// had succeeded and its report was overwritten before we read it).
		return r.finish(ctx, o, creatorv1.TokenDone, "")
	}
	return nil
}

// apply acts on what the agent says about this change's key.
func (r *Runner) apply(ctx context.Context, o store.OpenSwap, phase agentv1.UpgradePhase, outcome agentv1.UpgradeOutcome, reason string) error {
	if phase != agentv1.UpgradeDone {
		return r.st.SetSwapPhase(ctx, o.ID, string(phase))
	}
	switch outcome {
	case agentv1.UpgradeSucceeded:
		return r.finish(ctx, o, creatorv1.TokenDone, "")
	case agentv1.UpgradeRolledBack:
		return r.finish(ctx, o, creatorv1.TokenRolledBack, reason)
	default: // failed, or a word this creator does not know: the safe reading
		if reason == agentv1.UpgradeReasonInstanceGone {
			return r.finish(ctx, o, creatorv1.TokenFailed, ReasonInstanceGone)
		}
		return r.finish(ctx, o, creatorv1.TokenFailed, reason)
	}
}

func (r *Runner) finish(ctx context.Context, o store.OpenSwap, state creatorv1.TokenSwapState, reason string) error {
	ended, err := r.st.FinishSwap(ctx, o.ID, store.SwapResult{State: state, Reason: reason}, r.now())
	if err != nil {
		return err
	}
	if ended {
		r.log.Info("token change ended", "swap", o.ID, "instance", o.Instance, "state", state, "reason", reason)
	}
	return nil
}
