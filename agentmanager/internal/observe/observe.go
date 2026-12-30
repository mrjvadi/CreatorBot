// Package observe answers monitord's look at this server: the state of the
// platform's containers and the error lines they wrote, scrubbed.
//
// The server is shared with other people's projects. Only two kinds of
// container are ever looked at: a central service (name cb-*, labelled
// platform.creatorbot) and an instance this agent made (name inst-<hash>,
// labelled platform.managed). Both the name and the label are checked here,
// whatever the engine's filter returned.
package observe

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/agentmanager/internal/agent"
	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/runtime"
	"github.com/mrjvadi/agentmanager/internal/scrub"
)

// LabelPlatform marks the platform's own services.
const LabelPlatform = "platform.creatorbot"

// Limits of one look, so that a noisy container costs the server and the bus
// a bounded amount.
const (
	firstLookback = 10 * time.Minute // for a container without a mark
	maxLookback   = 24 * time.Hour   // older lines are skipped and said so
	maxBytes      = 2 << 20          // log bytes read per container
	maxPerOne     = 30               // distinct errors per container
	maxEvents     = 200              // distinct errors per reply
	budget        = 15 * time.Second
)

var (
	platformName = regexp.MustCompile(`^cb-[a-z0-9][a-z0-9_-]*$`) //nolint:gochecknoglobals // compiled once
	instanceName = regexp.MustCompile(`^inst-[0-9a-f]{24}$`)      //nolint:gochecknoglobals // compiled once
)

// Engine is the part of the container engine observation needs. It can only
// read.
type Engine interface {
	List(ctx context.Context, label, value string) ([]runtime.State, error)
	Logs(ctx context.Context, id string, since time.Time, fn func(at time.Time, line []byte) bool) error
}

// Observer answers observe requests.
type Observer struct {
	engine  Engine
	server  string
	auth    *auth.Authorizer
	secrets []string
	disk    func() monitorv1.Disk
	users   func(ctx context.Context, name string) *int
	now     func() time.Time
	log     *slog.Logger

	busy chan struct{}
}

// Config builds an Observer. Disk, Now and Log may be nil.
type Config struct {
	Engine Engine
	Server string
	// Auth admits the callers that may observe; it is not the authorizer of
	// the agent's commands.
	Auth *auth.Authorizer
	// Secrets are the agent's own, removed from every line.
	Secrets []string
	Disk    func() monitorv1.Disk
	// Users asks a running instance, by container name, how many users it has;
	// nil or a nil answer means unknown.
	Users func(ctx context.Context, name string) *int
	Now   func() time.Time
	Log   *slog.Logger
}

// New returns an Observer.
func New(c Config) *Observer {
	if c.Disk == nil {
		c.Disk = func() monitorv1.Disk { return monitorv1.Disk{} }
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	return &Observer{
		engine: c.Engine, server: c.Server, auth: c.Auth, secrets: c.Secrets,
		disk: c.Disk, users: c.Users, now: c.Now, log: c.Log, busy: make(chan struct{}, 1),
	}
}

type target struct {
	state runtime.State
	kind  string
}

// Observe reads the server once. Only one look runs at a time.
func (o *Observer) Observe(ctx context.Context, req monitorv1.ObserveRequest) (monitorv1.ObserveReply, error) {
	var none monitorv1.ObserveReply
	if err := o.auth.Check(req.Caller.ServiceID, req.Caller.ServiceKey); err != nil {
		o.log.Warn("observe refused", "caller", req.Caller.ServiceID, "reason", err.Error())
		return none, errorsv1.New(errorsv1.CodePermissionDenied, "not allowed to observe")
	}
	if err := req.Validate(); err != nil {
		return none, errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())
	}
	select {
	case o.busy <- struct{}{}:
		defer func() { <-o.busy }()
	default:
		return none, errorsv1.New(errorsv1.CodeUnavailable, "another observation is running")
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	targets, err := o.targets(ctx)
	if err != nil {
		o.log.Error("observe: list containers", "err", err)
		return none, errorsv1.New(errorsv1.CodeUnavailable, "the container engine did not answer")
	}
	reply := monitorv1.ObserveReply{Server: o.server, At: o.now(), Disk: o.disk()}
	clean := o.scrubber(targets)
	room := maxEvents
	for _, t := range targets {
		c := describe(t)
		if req.Logs {
			more := o.read(ctx, t.state, req.Marks[t.state.Name], min(room, maxPerOne), clean, &c)
			reply.More = reply.More || more
			room -= len(c.Events)
		}
		reply.Containers = append(reply.Containers, c)
	}
	o.countUsers(ctx, reply.Containers)
	return reply, nil
}

// targets lists the containers that may be looked at, in name order.
func (o *Observer) targets(ctx context.Context) ([]target, error) {
	var out []target
	for _, k := range []struct {
		label, kind string
		name        *regexp.Regexp
	}{
		{LabelPlatform, monitorv1.KindPlatform, platformName},
		{agent.LabelManaged, monitorv1.KindInstance, instanceName},
	} {
		states, err := o.engine.List(ctx, k.label, "true")
		if err != nil {
			return nil, err
		}
		for _, st := range states {
			if k.name.MatchString(st.Name) && st.Labels[k.label] == "true" {
				out = append(out, target{state: st, kind: k.kind})
			}
		}
	}
	slices.SortFunc(out, func(a, b target) int { return strings.Compare(a.state.Name, b.state.Name) })
	return out, nil
}

// scrubber knows the secrets of every container looked at, so that one
// printing another's gives nothing away either.
func (o *Observer) scrubber(targets []target) *scrub.Scrubber {
	known := slices.Clone(o.secrets)
	for _, t := range targets {
		known = append(known, scrub.FromEnv(t.state.Env)...)
	}
	return scrub.New(known...)
}

func describe(t target) monitorv1.Container {
	st := t.state
	return monitorv1.Container{
		Name: st.Name, Kind: t.kind,
		Instance: st.Labels[agent.LabelInstance], Product: st.Labels[agent.LabelProduct], Version: st.Labels[agent.LabelVersion],
		State: st.Status, ExitCode: st.ExitCode, OOMKilled: st.OOMKilled, Restarts: st.RestartCount,
		StartedAt: st.StartedAt, FinishedAt: st.FinishedAt,
	}
}

// read fills c with the errors written after mark and reports whether lines
// were left unread. A log that cannot be read leaves the mark where it was.
func (o *Observer) read(ctx context.Context, st runtime.State, mark time.Time, room int,
	clean *scrub.Scrubber, c *monitorv1.Container) (more bool) {
	now := o.now()
	since := mark
	switch {
	case since.IsZero():
		since = now.Add(-firstLookback)
	case since.Before(now.Add(-maxLookback)):
		since, c.Skipped = now.Add(-maxLookback), true
	}
	c.Mark = since
	col := newCollector(clean, room)
	read := 0
	err := o.engine.Logs(ctx, st.ID, since, func(at time.Time, line []byte) bool {
		if !at.After(since) {
			return true
		}
		if read >= maxBytes || !col.line(at, line) {
			more = true
			return false
		}
		read += len(line)
		if at.After(c.Mark) {
			c.Mark = at
		}
		return true
	})
	if err != nil {
		o.log.Warn("observe: read log", "container", st.Name, "err", err)
		c.Mark, c.Skipped = mark, false
		return false
	}
	c.Events = col.events()
	return more
}
