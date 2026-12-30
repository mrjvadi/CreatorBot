// Package rollout moves running instances to another release of their
// product. It is the runner behind creator's rollouts (agentmanager/UPGRADE.md
// §5): every few seconds it resolves the upgrades in flight from what the
// agents reported, sends the migration jobs that must precede them, starts as
// many pending items as each rollout's batch allows, and ends the rollouts
// that ran out of items.
//
// Everything it knows is in Postgres, so a creatord restart loses nothing and
// two replicas are safe. The order that matters is the saga's: an item is
// claimed in the database before the agent is told (store.AdvanceRollout),
// and the command carries a key derived from the item ("up:<item>"), so a
// crash between the two is repaired by sending the same key again, which the
// agent answers with Duplicate. Nothing here restarts anything by itself: the
// agent does that, and reports.
package rollout

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// Store is the storage the runner needs; *store.Store is one.
type Store interface {
	UpgradingItems(ctx context.Context, limit int) ([]store.UpgradingItem, error)
	ItemResend(ctx context.Context, item string, now time.Time) error
	SetItemPhase(ctx context.Context, item, phase string, now time.Time) error
	FinishItem(ctx context.Context, item string, res store.ItemResult, now time.Time) (bool, error)
	RunningRollouts(ctx context.Context) ([]string, error)
	AdvanceRollout(ctx context.Context, rolloutID string, now time.Time, decide func(store.Candidate) store.Decision) ([]store.Claim, error)
	FinishRollouts(ctx context.Context, now time.Time) (int, error)
	ClaimMigrations(ctx context.Context, now time.Time, resend, deadline time.Duration) ([]store.MigrationJob, error)
	FailMigration(ctx context.Context, version, server, reason string, now time.Time) error
	PlanFixes(ctx context.Context, plan store.FixPlan, now time.Time) (int, error)
}

// Agent is what the runner asks of the agents; agentclient.Client is one.
type Agent interface {
	Upgrade(ctx context.Context, serverID, key, instanceID, artifactRef, version string, memoryMB int64) error
	Job(ctx context.Context, serverID, key, product, version, artifactRef string) error
	UpgradeStatus(ctx context.Context, serverID, instanceID string) (*agentv1.UpgradeStatus, error)
}

// Config tunes the runner. Zero values take the ADR's defaults.
type Config struct {
	// MaxSilence is how long a server may be quiet before its items wait.
	MaxSilence time.Duration
	// ItemResend is how long an upgrading item may go without a report
	// before its command is sent again (same key). Default 30s.
	ItemResend time.Duration
	// ItemDeadline is how long it may go without any report before it is
	// failed (agent_silent / server_unreachable). Default 10m.
	ItemDeadline time.Duration
	// JobResend and JobDeadline are the same for migrate jobs. Defaults 30s
	// and 20m.
	JobResend, JobDeadline time.Duration
	// FixEvery paces the automatic fixes' catch-up (default 30s; negative:
	// every pass). FixBatch is how many bots a fix updates at once after the
	// first one. OperatorUsers ("user:<id>") own the bots a fix tries first.
	FixEvery      time.Duration
	FixBatch      int
	OperatorUsers []string
}

// Runner is the loop.
type Runner struct {
	st  Store
	ag  Agent
	now func() time.Time
	cfg Config
	log *slog.Logger

	lastPlan time.Time // Tick is called by one goroutine
}

// New builds a runner.
func New(st Store, ag Agent, now func() time.Time, cfg Config, log *slog.Logger) (*Runner, error) {
	if st == nil || ag == nil || now == nil {
		return nil, errors.New("rollout: a store, an agent client and a clock are required")
	}
	if cfg.MaxSilence <= 0 {
		cfg.MaxSilence = time.Minute
	}
	if cfg.ItemResend <= 0 {
		cfg.ItemResend = 30 * time.Second
	}
	if cfg.ItemDeadline <= 0 {
		cfg.ItemDeadline = 10 * time.Minute
	}
	if cfg.JobResend <= 0 {
		cfg.JobResend = 30 * time.Second
	}
	if cfg.JobDeadline <= 0 {
		cfg.JobDeadline = 20 * time.Minute
	}
	if cfg.FixEvery == 0 {
		cfg.FixEvery = DefaultFixEvery
	}
	if cfg.FixBatch <= 0 {
		cfg.FixBatch = DefaultFixBatch
	}
	cfg.FixBatch = min(cfg.FixBatch, creatorv1.MaxRolloutBatch)
	if log == nil {
		log = slog.Default()
	}
	return &Runner{st: st, ag: ag, now: now, cfg: cfg, log: log}, nil
}

// Tick is one pass: resolve, migrate, advance, finish. It returns the first
// storage error; a command that could not be sent is not one (the next pass
// sends it again).
func (r *Runner) Tick(ctx context.Context) error {
	if err := r.resolve(ctx); err != nil {
		return err
	}
	if err := r.planFixes(ctx); err != nil {
		return err
	}
	if err := r.migrate(ctx); err != nil {
		return err
	}
	if err := r.advance(ctx); err != nil {
		return err
	}
	if n, err := r.st.FinishRollouts(ctx, r.now()); err != nil {
		return err
	} else if n > 0 {
		r.log.Info("rollouts finished", "count", n)
	}
	return nil
}

// ── resolve ────────────────────────────────────────────────────────────────

func (r *Runner) resolve(ctx context.Context) error {
	items, err := r.st.UpgradingItems(ctx, 500)
	if err != nil {
		return err
	}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.resolveItem(ctx, it); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) resolveItem(ctx context.Context, it store.UpgradingItem) error {
	now := r.now()
	// A teardown wins over an upgrade, wherever the upgrade is.
	if it.Desired == "removed" {
		return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemSkipped, Reason: creatorv1.ItemReasonRemoved})
	}
	if it.ReportKey == it.AgentKey {
		return r.apply(ctx, it, agentv1.UpgradePhase(it.ReportPhase), agentv1.UpgradeOutcome(it.ReportOutcome), it.ReportReason)
	}
	// No report about this key yet.
	if now.Sub(it.StartedAt) > r.cfg.ItemDeadline {
		return r.silent(ctx, it)
	}
	if now.Sub(it.LastSentAt) > r.cfg.ItemResend {
		if err := r.st.ItemResend(ctx, it.ID, now); err != nil {
			return err
		}
		return r.send(ctx, it)
	}
	return nil
}

// apply acts on what the agent says about an item's key.
func (r *Runner) apply(ctx context.Context, it store.UpgradingItem, phase agentv1.UpgradePhase, outcome agentv1.UpgradeOutcome, reason string) error {
	if phase != agentv1.UpgradeDone {
		return r.st.SetItemPhase(ctx, it.ID, string(phase), r.now())
	}
	switch outcome {
	case agentv1.UpgradeSucceeded:
		return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemDone})
	case agentv1.UpgradeRolledBack:
		return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemRolledBack, Reason: reason})
	default: // failed, or a word this creator does not know: the safe reading
		if reason == agentv1.UpgradeReasonInstanceGone {
			return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemSkipped, Reason: creatorv1.ItemReasonRemoved})
		}
		return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemFailed, Reason: reason})
	}
}

// silent handles an item past its deadline with no report: ask the agent once;
// if it knows the key, believe it, otherwise fail the item.
func (r *Runner) silent(ctx context.Context, it store.UpgradingItem) error {
	st, err := r.ag.UpgradeStatus(ctx, it.Server, it.Instance)
	if err != nil {
		if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
			return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemFailed, Reason: creatorv1.ItemReasonAgentSilent})
		}
		return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemFailed, Reason: creatorv1.ItemReasonServerUnreachable})
	}
	if st != nil && st.Key == it.AgentKey {
		return r.apply(ctx, it, st.Phase, st.Outcome, st.Reason)
	}
	return r.finish(ctx, it, store.ItemResult{State: creatorv1.ItemFailed, Reason: creatorv1.ItemReasonAgentSilent})
}

func (r *Runner) finish(ctx context.Context, it store.UpgradingItem, res store.ItemResult) error {
	ended, err := r.st.FinishItem(ctx, it.ID, res, r.now())
	if err != nil {
		return err
	}
	if ended {
		r.log.Info("upgrade item ended", "item", it.ID, "instance", it.Instance, "to", it.ToVersion,
			"state", res.State, "reason", res.Reason)
	}
	return nil
}

// send delivers an item's command. A refusal ends the item; a transport
// failure leaves it for the next resend.
func (r *Runner) send(ctx context.Context, it store.UpgradingItem) error {
	return r.afterSend(ctx, it, r.ag.Upgrade(ctx, it.Server, it.AgentKey, it.Instance, it.ToArtifact, it.ToVersion, it.ToMemoryMB))
}

func (r *Runner) afterSend(ctx context.Context, it store.UpgradingItem, err error) error {
	if err == nil {
		return nil
	}
	res, refused := refusal(err)
	if !refused {
		r.log.Warn("upgrade command not delivered; will be sent again", "item", it.ID, "instance", it.Instance, "server", it.Server, "err", err)
		return nil
	}
	return r.finish(ctx, it, res)
}

// refusal turns an agent's refusal into the item's ending. ok is false for a
// transport failure (no responder, timeout), which is never a verdict.
func refusal(err error) (store.ItemResult, bool) {
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeUnavailable, errorsv1.CodeDeadlineExceeded, errorsv1.CodeInternal, errorsv1.CodeResourceExhausted, errorsv1.CodeConflict:
		return store.ItemResult{}, false
	}
	reason := errorsv1.Reason(err)
	switch reason {
	case agentv1.ReasonInstanceGone:
		return store.ItemResult{State: creatorv1.ItemSkipped, Reason: creatorv1.ItemReasonRemoved}, true
	case agentv1.ReasonImageNotPresent:
		return store.ItemResult{State: creatorv1.ItemFailed, Reason: creatorv1.ItemReasonImageMissing}, true
	}
	res := store.ItemResult{State: creatorv1.ItemFailed, Reason: creatorv1.ItemReasonRefused}
	if reason != "" {
		res.PauseNote = fmt.Sprintf("%s (%s)", creatorv1.ItemReasonRefused, reason)
	}
	return res, true
}

// ── migrations ─────────────────────────────────────────────────────────────

func (r *Runner) migrate(ctx context.Context) error {
	jobs, err := r.st.ClaimMigrations(ctx, r.now(), r.cfg.JobResend, r.cfg.JobDeadline)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		err := r.ag.Job(ctx, j.Server, j.Key, j.Product, j.VersionName, j.ArtifactRef)
		if err == nil {
			continue
		}
		res, refused := refusal(err)
		if !refused || errorsv1.Reason(err) == agentv1.ReasonJobInProgress {
			r.log.Warn("migrate job not delivered; will be sent again", "version", j.Version, "server", j.Server, "err", err)
			continue
		}
		why := res.Reason
		if word := errorsv1.Reason(err); word != "" {
			why = word
		}
		if err := r.st.FailMigration(ctx, j.Version, j.Server, why, r.now()); err != nil {
			return err
		}
	}
	return nil
}

// ── advance ────────────────────────────────────────────────────────────────

func (r *Runner) advance(ctx context.Context) error {
	ids, err := r.st.RunningRollouts(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := r.now()
		claims, err := r.st.AdvanceRollout(ctx, id, now, func(c store.Candidate) store.Decision { return r.Decide(now, c) })
		if err != nil {
			return err
		}
		for _, cl := range claims {
			it := store.UpgradingItem{ID: cl.Item, Instance: cl.Instance, Server: cl.Server, AgentKey: cl.AgentKey,
				ToArtifact: cl.ArtifactRef, ToVersion: cl.Version, ToMemoryMB: cl.MemoryMB}
			r.log.Info("upgrade item started", "rollout", id, "item", cl.Item, "instance", cl.Instance, "to", cl.Version)
			if err := r.send(ctx, it); err != nil {
				return err
			}
		}
	}
	return nil
}

// Decide is the eligibility policy (UPGRADE.md §5.4 step 2, §5.6) for a
// pending item whose turn has come. It is a pure function of the candidate
// and the clock.
func (r *Runner) Decide(now time.Time, c store.Candidate) store.Decision {
	skip := func(reason string) store.Decision { return store.Decision{Action: store.ActSkip, Reason: reason} }
	wait := func(reason string) store.Decision { return store.Decision{Action: store.ActWait, Reason: reason} }
	switch {
	case c.Desired == "removed":
		return skip(creatorv1.ItemReasonRemoved)
	case c.Desired != "running":
		// An upgrade starts a container; only an operator's resume may start
		// a suspended bot.
		return skip(creatorv1.ItemReasonNotRunning)
	case c.InstanceVersion == c.ToVersion:
		return skip(creatorv1.ItemReasonAlreadyCurrent)
	case c.Kind == creatorv1.RolloutFix:
		return r.decideFix(now, c)
	case c.FromFilter != "" && c.InstanceVersion != c.FromFilter:
		return skip(creatorv1.ItemReasonSuperseded)
	case c.RunsNewer && !c.AllowDowngrade:
		return skip(creatorv1.ItemReasonSuperseded)
	case c.InGrace && c.Kind == creatorv1.RolloutFleet && !c.IncludeGrace:
		return skip(creatorv1.ItemReasonNotRunning)
	case c.Busy:
		return store.Decision{Action: store.ActHold} // another upgrade of this instance is in flight
	case c.Server == "" || c.ServerLastSeen.IsZero() || now.Sub(c.ServerLastSeen) > r.cfg.MaxSilence:
		return wait(creatorv1.ItemReasonWaitingServer)
	case !slices.Contains(c.ServerImages, c.ToArtifact):
		return wait(creatorv1.ItemReasonWaitingImage)
	case c.Migrates && c.Migration == "failed":
		return store.Decision{Action: store.ActFail, Reason: creatorv1.ItemReasonMigrationFailed}
	case c.Migrates && c.Migration != "succeeded":
		return wait(creatorv1.ItemReasonWaitingMigration)
	}
	return store.Decision{Action: store.ActClaim}
}
