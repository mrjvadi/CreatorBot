// Package alert decides, from what is known now, which problems exist. It is
// pure: no clock, network or database; the time is part of the input.
package alert

import (
	"slices"
	"strconv"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/store"
)

// The kinds of problem. Each is also the text key of its message.
const (
	KindAgent   = "agent"
	KindService = "service"
	KindFailed  = "failed"
	KindRestart = "restart"
	KindError   = "error"
	KindSpike   = "spike"
	KindDisk    = "disk"
	KindMemory  = "memory"
	// Sign-in events (LAW-MONITOR-02): news the panel reports, not problems
	// the rules judge. They are never closed by reconcile; the deliverer
	// closes one once every chat has been told.
	KindLogin       = "login"
	KindLoginFailed = "login_failed"
)

// Outcomes say how a problem ended, in the "outcome" argument.
const (
	OutcomeRecovered = "recovered"
	OutcomeQuiet     = "quiet"  // an error that stopped happening
	OutcomeMarked    = "marked" // an error marked resolved by hand
)

// The thresholds.
const (
	SilentAfter   = time.Minute      // an agent without a heartbeat
	ServiceDown   = time.Minute      // a service not answering
	RestartWindow = 10 * time.Minute // restarts counted together
	restartLoop   = 3
	ErrorFresh    = time.Hour // a new error alerts, and stays open while it repeats
	spikeFloor    = 20
	spikeTimes    = 5
	diskPercent   = 10
	diskFloorMB   = 3 << 10
	memoryPercent = 10
)

// World is everything the rules look at.
type World struct {
	Now time.Time
	// Since is when the monitor started: an agent is not silent for what
	// was missed while nobody listened.
	Since      time.Time
	Servers    []monitorv1.Server
	Components []monitorv1.Component
	Restarts   map[string]int
	Errors     []store.Activity
	// Edges is nil while creator has not answered.
	Edges *creatorv1.EdgeHealth
}

// Condition is a problem that holds now.
type Condition struct {
	Key, Kind string
	Severity  monitorv1.Severity
	Args      map[string]string
	// Keep says the condition only holds an alert already open open; it does
	// not open one.
	Keep bool
}

// Result is what the rules found.
type Result struct {
	Conditions []Condition
	// Silent are the servers whose agent is not heard: what was last known
	// of them is stale.
	Silent map[string]bool
	// EdgesUnknown: nothing is known of the edge servers now.
	EdgesUnknown bool
}

// Evaluate applies every rule.
func Evaluate(w World) Result {
	r := Result{Silent: map[string]bool{}}
	for _, s := range w.Servers {
		r.server(w, s)
	}
	r.services(w)
	for _, c := range w.Components {
		r.component(w, c)
	}
	for _, e := range w.Errors {
		r.errorGroup(w, e)
	}
	r.edges(w)
	return r
}

func (r *Result) add(kind, key string, severity monitorv1.Severity, args map[string]string) {
	r.Conditions = append(r.Conditions, Condition{Key: key, Kind: kind, Severity: severity, Args: args})
}

func (r *Result) server(w World, s monitorv1.Server) {
	last := s.LastHeartbeat
	if last.Before(w.Since) {
		last = w.Since
	}
	args := map[string]string{"server": s.Server}
	if w.Now.Sub(last) > SilentAfter {
		r.Silent[s.Server] = true
		r.add(KindAgent, KindAgent+":"+s.Server, monitorv1.SeverityUrgent, args)
		return
	}
	d := s.Disk
	if d.TotalMB > 0 && (d.FreeMB*100 < d.TotalMB*diskPercent || d.FreeMB < diskFloorMB) {
		r.add(KindDisk, KindDisk+":"+s.Server, monitorv1.SeverityUrgent,
			map[string]string{"server": s.Server, "free": strconv.FormatInt(d.FreeMB>>10, 10)})
	}
	if s.MemTotalMB > 0 && s.MemAvailableMB*100 < s.MemTotalMB*memoryPercent {
		r.add(KindMemory, KindMemory+":"+s.Server, monitorv1.SeverityImportant,
			map[string]string{"server": s.Server, "free": strconv.FormatInt(s.MemAvailableMB/100*100, 10)})
	}
}

// services raises one alert per central service, however many ways it was
// seen to be down.
func (r *Result) services(w World) {
	down := map[string]monitorv1.Component{}
	for _, c := range w.Components {
		if c.Kind == ComponentBot || c.State == StateRunning || w.Now.Sub(c.Since) < ServiceDown || r.Silent[c.Server] {
			continue
		}
		if _, seen := down[c.Name]; !seen || c.Server != "" {
			down[c.Name] = c
		}
	}
	for name, c := range down {
		r.add(KindService, KindService+":"+name, monitorv1.SeverityUrgent,
			map[string]string{"name": name, "server": c.Server, "state": c.State})
	}
	slices.SortFunc(r.Conditions, func(a, b Condition) int { return strings.Compare(a.Key, b.Key) })
}

// The component kinds and the states the rules read.
const (
	ComponentBot     = "bot"
	ComponentService = "service"
	ComponentProbe   = "probe"
	StateRunning     = "running"
	StateFailed      = "failed"
)

func (r *Result) component(w World, c monitorv1.Component) {
	if r.Silent[c.Server] {
		return
	}
	name := c.Name
	args := map[string]string{"name": name, "server": c.Server, "product": c.Product}
	if c.Kind == ComponentBot && c.State == StateFailed {
		args["reason"] = c.Reason
		r.add(KindFailed, KindFailed+":"+c.ID, monitorv1.SeverityImportant, args)
		return
	}
	if n := w.Restarts[c.ID]; n >= restartLoop {
		args["count"] = strconv.Itoa(n)
		r.add(KindRestart, KindRestart+":"+c.ID, monitorv1.SeverityImportant, args)
	}
}

func (r *Result) errorGroup(w World, e store.Activity) {
	if e.Resolved || w.Now.Sub(e.LastAt) > ErrorFresh {
		return
	}
	id := strconv.FormatInt(e.ID, 10)
	args := func(count int64) map[string]string {
		return map[string]string{"id": id, "source": e.Source, "message": e.Message,
			"errkind": e.Kind, "error": e.Error, "code": e.Code,
			"count": strconv.FormatInt(Rounded(count), 10)}
	}
	r.Conditions = append(r.Conditions, Condition{
		Key: KindError + ":" + id, Kind: KindError, Severity: monitorv1.SeverityImportant, Args: args(e.Count),
		Keep: w.Now.Sub(e.OpenedAt) > ErrorFresh,
	})
	if e.Recent >= spikeFloor {
		// Before covers twelve periods of five minutes.
		r.Conditions = append(r.Conditions, Condition{
			Key: KindSpike + ":" + id, Kind: KindSpike, Severity: monitorv1.SeverityImportant, Args: args(e.Recent),
			Keep: e.Recent*12 < e.Before*spikeTimes,
		})
	}
}

// Rounded keeps the first digit of a count, so that a message about an error
// that keeps happening is edited now and then and not at every line.
func Rounded(n int64) int64 {
	unit := int64(1)
	for n/unit >= 10 {
		unit *= 10
	}
	return n / unit * unit
}

// Held says an open alert must be left as it is: what it speaks of cannot be
// seen now.
func (r Result) Held(a store.Alert) bool {
	if edgeKind(a.Kind) {
		return r.EdgesUnknown
	}
	if a.Kind == KindAgent || len(r.Silent) == 0 {
		return false
	}
	return a.Kind == KindError || a.Kind == KindSpike || r.Silent[a.Args["server"]]
}
