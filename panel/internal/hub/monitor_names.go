package hub

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// monitord knows a bot by its instance id, an operator by its @username. The
// hub adds "names" (instance → username, owner) to every monitoring answer
// that mentions bots, asked from creator in one read. A name creator cannot
// give is simply absent and the page shows the id.

const (
	instancePrefix = "inst:"
	// namesTime bounds what a page waits for names.
	namesTime = 2 * time.Second
)

type botName struct {
	Username string `json:"username,omitempty"`
	Owner    string `json:"owner,omitempty"`
}

// named is reply with the names of the bots it mentions.
func (h *Hub) named(ctx context.Context, m console.MonitorAdmin, reply any, failed error, ids []string) (any, error) {
	if failed != nil {
		return nil, failed
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for k, v := range fields {
		out[k] = v
	}
	out["names"] = h.botNames(ctx, m, ids)
	return out, nil
}

func (h *Hub) botNames(ctx context.Context, m console.MonitorAdmin, ids []string) map[string]botName {
	ids = slices.Clone(ids) // never mutate the caller's slice
	ids = slices.DeleteFunc(ids, func(id string) bool { return !strings.HasPrefix(id, instancePrefix) })
	slices.Sort(ids)
	ctx, cancel := context.WithTimeout(ctx, namesTime)
	defer cancel()
	out := map[string]botName{}
	for batch := range slices.Chunk(slices.Compact(ids), creatorv1.MaxNames) {
		items, err := m.InstanceNames(ctx, batch)
		if err != nil {
			h.log.Warn("bot names unavailable", "err", err)
			break
		}
		for _, n := range items {
			out[n.Instance] = botName{Username: n.Username, Owner: n.Owner}
		}
	}
	return out
}

func overviewBots(o monitorv1.Overview) []string {
	ids := make([]string, 0, len(o.Components))
	for _, c := range o.Components {
		ids = append(ids, c.Name)
	}
	return ids
}

func alertBots(list monitorv1.AlertList) []string {
	ids := make([]string, 0, len(list.Items))
	for _, a := range list.Items {
		ids = append(ids, a.Args["name"])
	}
	return ids
}

// Error samples name a bot by its component id, "bot:<instance>".
func errorBots(e monitorv1.ErrorDetail) []string {
	var ids []string
	for _, s := range e.Samples {
		ids = append(ids, strings.TrimPrefix(s.Component, "bot:"))
	}
	return ids
}

// An action's target is the instance, on a confirmation followed by the id of
// the person who confirmed.
func actionBots(list monitorv1.ActionList) []string {
	ids := make([]string, 0, len(list.Items))
	for _, a := range list.Items {
		target := a.Target
		if strings.HasPrefix(target, instancePrefix) {
			if parts := strings.Split(target, ":"); len(parts) > 2 {
				target = parts[0] + ":" + parts[1]
			}
		}
		ids = append(ids, target)
	}
	return ids
}

// errorListBots names bots in the error list the same way detail does:
// a group whose source is an instance id.
func errorListBots(list monitorv1.ErrorList) []string {
	ids := make([]string, 0, len(list.Items))
	for _, e := range list.Items {
		ids = append(ids, e.Source)
	}
	return ids
}
