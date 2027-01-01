// Package watch is the monitor's clock: it gathers, judges and tells, at
// their own intervals.
package watch

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/collect"
	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/switches"
)

// Intervals between the parts of the work.
type Intervals struct {
	Judge, Observe, Probe time.Duration
}

// Watcher runs the passes. Deliverer may be nil: without a bot, alerts are
// recorded and shown in the panel only.
type Watcher struct {
	Store     *store.Store
	Collector *collect.Collector
	Deliverer *deliver.Deliverer
	// Muted, when set and true, keeps alerts for later: there is no bot token.
	Muted   func() bool
	Targets collect.Targets
	HTTP    *http.Client
	// Edges asks creator about the edge servers; nil means they are not watched.
	Edges func(context.Context) (creatorv1.EdgeHealth, error)
	Every Intervals
	Now   func() time.Time
	Log   *slog.Logger

	since, observed, probed time.Time
	edges                   *creatorv1.EdgeHealth
}

// Run works until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	w.since = w.Now()
	t := time.NewTicker(w.Every.Judge)
	defer t.Stop()
	for {
		if err := w.Pass(ctx); err != nil && ctx.Err() == nil {
			w.Log.Error("pass", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass does whatever is due now.
func (w *Watcher) Pass(ctx context.Context) error {
	now := w.Now()
	if w.since.IsZero() {
		w.since = now
	}
	stored, err := w.Store.Switches(ctx)
	if err != nil {
		return err
	}
	on := switches.Set(stored)
	if !on.On(switches.Monitoring) {
		return nil
	}
	if err := w.gather(ctx, now, on); err != nil {
		return err
	}
	if err := w.judge(ctx, now, on); err != nil {
		return err
	}
	if w.Deliverer == nil || w.Muted != nil && w.Muted() {
		return nil
	}
	if err := w.Deliverer.Alerts(ctx, now); err != nil {
		return err
	}
	if !on.On(switches.Digest) {
		return nil
	}
	return w.Deliverer.Digest(ctx, now)
}

func (w *Watcher) gather(ctx context.Context, now time.Time, on switches.Set) error {
	if now.Sub(w.probed) >= w.Every.Probe {
		w.probed = now
		if err := w.Collector.Probe(ctx, w.HTTP, w.Targets); err != nil {
			return err
		}
	}
	if now.Sub(w.observed) < w.Every.Observe {
		return nil
	}
	w.observed = now
	w.askEdges(ctx)
	return w.Collector.Observe(ctx, on.On(switches.Logs))
}

// askEdges keeps the last answer only while creator gives one.
func (w *Watcher) askEdges(ctx context.Context) {
	w.edges = nil
	if w.Edges == nil {
		return
	}
	h, err := w.Edges(ctx)
	if err != nil {
		w.Log.Warn("edge servers not asked about", "err", err)
		return
	}
	w.edges = &h
}

func (w *Watcher) world(ctx context.Context, now time.Time) (alert.World, error) {
	world := alert.World{Now: now, Since: w.since, Edges: w.edges}
	var err error
	if world.Servers, err = w.Store.Servers(ctx); err != nil {
		return world, err
	}
	if world.Components, err = w.Store.Components(ctx); err != nil {
		return world, err
	}
	if world.Restarts, err = w.Store.Restarts(ctx, now.Add(-alert.RestartWindow)); err != nil {
		return world, err
	}
	world.Errors, err = w.Store.Active(ctx, now, now.Add(-alert.ErrorFresh))
	return world, err
}

// judge brings the stored alerts in line with what holds now.
func (w *Watcher) judge(ctx context.Context, now time.Time, on switches.Set) error {
	world, err := w.world(ctx, now)
	if err != nil {
		return err
	}
	open, err := w.Store.OpenAlerts(ctx)
	if err != nil {
		return err
	}
	resolved := map[string]bool{}
	for _, e := range world.Errors {
		if e.Resolved {
			resolved[strconv.FormatInt(e.ID, 10)] = true
		}
	}
	off := func(kind string) bool { return !on.On(switches.AlertKey(kind)) }
	if err := w.apply(ctx, now, alert.Reconcile(open, alert.Evaluate(world), off, resolved)); err != nil {
		return err
	}
	// Sign-in failures that stopped growing 5 minutes ago are told news.
	return w.Store.CloseStaleLoginFailures(ctx, now.Add(-5*time.Minute), now)
}

func (w *Watcher) apply(ctx context.Context, now time.Time, c alert.Changes) error {
	for _, o := range c.Open {
		if err := w.Store.Open(ctx, o.Key, o.Kind, o.Severity, o.Args, now); err != nil {
			return err
		}
	}
	for _, a := range c.Change {
		if err := w.Store.Change(ctx, a.ID, a.Args, now); err != nil {
			return err
		}
	}
	for _, a := range c.Close {
		if err := w.Store.CloseAlert(ctx, a.ID, a.Args, now); err != nil {
			return err
		}
	}
	return nil
}
