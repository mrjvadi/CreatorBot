// Package outgoing decides which bots send their requests to customers' panels
// out through an edge server, and through which one (edge/SPEC-FLEET.md,
// "Requests out"), and brings the running containers in line with that.
package outgoing

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// Edge is what the choice needs to know of one edge server.
type Edge struct {
	ID, Address                   string // Address is what a panel sees
	Joined, Paused, Draining, Out bool
	LastSeen, JoinedAt            time.Time
}

const (
	// healthyFor is how recent a report must be for an edge to take new bots.
	healthyFor = 45 * time.Second
	// movedAfter is how long an edge is silent before its bots leave it.
	movedAfter = 10 * time.Minute
)

func (e Edge) usable() bool { return e.Joined && e.Out && !e.Paused && !e.Draining }

func (e Edge) healthy(now time.Time) bool {
	return e.usable() && !e.LastSeen.IsZero() && now.Sub(e.LastSeen) <= healthyFor
}

// silent reports an edge that has not answered for long enough to move away.
func (e Edge) silent(now time.Time) bool {
	heard := e.LastSeen
	if heard.IsZero() {
		heard = e.JoinedAt
	}
	return now.Sub(heard) > movedAfter
}

// Exit is one instance's tie to an edge.
type Exit struct {
	Instance, Edge string
	Stay           bool
}

// pick is the edge with the fewest bots among those that pass, or "".
func pick(edges []Edge, load map[string]int, pass func(Edge) bool) string {
	best := ""
	for _, e := range edges {
		if pass(e) && (best == "" || load[e.ID] < load[best] || load[e.ID] == load[best] && e.ID < best) {
			best = e.ID
		}
	}
	return best
}

// Choose gives a new bot an edge: a healthy one, else one that may come back,
// else none.
func Choose(edges []Edge, load map[string]int, now time.Time) string {
	if id := pick(edges, load, func(e Edge) bool { return e.healthy(now) }); id != "" {
		return id
	}
	return pick(edges, load, Edge.usable)
}

// Move says where an existing tie should be now, or "" to leave it. A paused
// edge keeps its bots (their requests are refused); a silent one loses them
// after a while unless the owner chose to stay; an edge that is gone, drained
// or switched off loses them at once. Nothing moves without a healthy edge to
// go to.
func Move(x Exit, edges []Edge, load map[string]int, now time.Time) string {
	i := slices.IndexFunc(edges, func(e Edge) bool { return e.ID == x.Edge })
	if i >= 0 {
		cur := edges[i]
		leaving := cur.Draining || !cur.Out
		down := !cur.Paused && !x.Stay && cur.silent(now)
		if !leaving && !down {
			return ""
		}
	}
	return pick(edges, load, func(e Edge) bool { return e.ID != x.Edge && e.healthy(now) })
}

// AtLeast reports whether a release label is min or later. A label that is not
// a version is not.
func AtLeast(label, min string) bool {
	v, pre, ok := numbers(label)
	m, mpre, mok := numbers(min)
	if !ok || !mok {
		return false
	}
	c := slices.Compare(v, m)
	return c > 0 || c == 0 && (!pre || mpre)
}

func numbers(label string) ([]int, bool, bool) {
	core, _, pre := strings.Cut(label, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return nil, false, false
	}
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false, false
		}
		out[i] = n
	}
	return out, pre, true
}
