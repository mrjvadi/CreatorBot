// Package collect gathers what the monitor knows: the agents' heartbeats,
// their observations and the central services' health answers.
package collect

import (
	"context"
	"log/slog"
	"strings"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/store"
)

// stateMissing is a central service whose container is no longer there.
const stateMissing = "missing"

// maxRounds bounds how often one server is asked again for the rest of a long
// log in one pass.
const maxRounds = 5

// Agents asks an agent to observe its server.
type Agents interface {
	Observe(ctx context.Context, server string, req monitorv1.ObserveRequest) (monitorv1.ObserveReply, error)
}

// Collector writes what it gathers to the store.
type Collector struct {
	Store  *store.Store
	Agents Agents
	Caller agentv1.Caller
	Now    func() time.Time
	Log    *slog.Logger
}

// Heartbeat records a server's beat and the instances it holds.
func (c *Collector) Heartbeat(ctx context.Context, hb agentv1.Heartbeat) error {
	if err := hb.Validate(); err != nil {
		return err
	}
	now := c.Now()
	if err := c.Store.Beat(ctx, hb.Server, now, hb.MemTotalMB, hb.MemAvailableMB); err != nil {
		return err
	}
	seen := make([]store.Seen, 0, len(hb.Instances))
	ids := make([]string, 0, len(hb.Instances))
	for _, in := range hb.Instances {
		if in.Observed == agentv1.ObservedGone {
			continue
		}
		id := botID(in.Instance)
		ids = append(ids, id)
		seen = append(seen, store.Seen{
			ID: id, Kind: alert.ComponentBot, Name: in.Instance, Server: hb.Server,
			State: string(in.Observed), Reason: in.Reason,
		})
	}
	if err := c.Store.See(ctx, now, seen); err != nil {
		return err
	}
	return c.Store.Gone(ctx, now, hb.Server, alert.ComponentBot, ids)
}

// Observe asks every server that is being heard. One server's failure does
// not stop the others.
func (c *Collector) Observe(ctx context.Context, logs bool) error {
	servers, err := c.Store.Servers(ctx)
	if err != nil {
		return err
	}
	for _, s := range servers {
		if c.Now().Sub(s.LastHeartbeat) > alert.SilentAfter {
			continue
		}
		if err := c.server(ctx, s.Server, logs); err != nil {
			c.Log.Warn("observe", "server", s.Server, "err", err)
		}
	}
	return nil
}

func (c *Collector) server(ctx context.Context, server string, logs bool) error {
	for range maxRounds {
		marks, err := c.Store.Marks(ctx, server)
		if err != nil {
			return err
		}
		reply, err := c.Agents.Observe(ctx, server, monitorv1.ObserveRequest{Caller: c.Caller, Logs: logs, Marks: marks})
		if err != nil {
			return err
		}
		if err := c.apply(ctx, server, reply); err != nil {
			return err
		}
		if !reply.More {
			return nil
		}
	}
	return nil
}

// apply records one reply. The server is the one asked, whatever the reply
// says.
func (c *Collector) apply(ctx context.Context, server string, reply monitorv1.ObserveReply) error {
	now := c.Now()
	containers := make([]store.Container, 0, len(reply.Containers))
	var seen []store.Seen
	present := map[string]bool{}
	for _, ct := range reply.Containers {
		out := store.Container{Container: ct}
		switch ct.Kind {
		case monitorv1.KindPlatform:
			name := strings.TrimPrefix(ct.Name, "cb-")
			out.Component, out.Source = "svc:"+name, name
			present[out.Component] = true
			if ct.State == alert.StateRunning {
				if err := c.Store.Unforget(ctx, name); err != nil {
					return err
				}
			}
			seen = append(seen, store.Seen{ID: out.Component, Kind: alert.ComponentService, Name: name, Server: server, State: ct.State})
		case monitorv1.KindInstance:
			if ct.Instance == "" {
				continue
			}
			out.Component, out.Source = botID(ct.Instance), ct.Product
			if err := c.Store.Describe(ctx, out.Component, ct.Product, ct.Version); err != nil {
				return err
			}
			if err := c.Store.SetUsers(ctx, out.Component, ct.Users); err != nil {
				return err
			}
		default:
			continue
		}
		containers = append(containers, out)
	}
	if err := c.missing(ctx, server, present, &seen); err != nil {
		return err
	}
	if err := c.Store.See(ctx, now, seen); err != nil {
		return err
	}
	if err := c.Store.Ingest(ctx, server, now, containers); err != nil {
		return err
	}
	return c.Store.SetDisk(ctx, server, reply.Disk)
}

func (c *Collector) missing(ctx context.Context, server string, present map[string]bool, seen *[]store.Seen) error {
	known, err := c.Store.Components(ctx)
	if err != nil {
		return err
	}
	for _, k := range known {
		if k.Server == server && k.Kind == alert.ComponentService && !present[k.ID] {
			*seen = append(*seen, store.Seen{ID: k.ID, Kind: k.Kind, Name: k.Name, Server: server, State: stateMissing})
		}
	}
	return nil
}

func botID(instance string) string { return "bot:" + instance }
