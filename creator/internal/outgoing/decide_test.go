package outgoing

import (
	"testing"
	"time"
)

var now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func edge(id string, seenAgo time.Duration) Edge {
	return Edge{ID: id, Address: "192.0.2." + id[1:], Joined: true, Out: true, LastSeen: now.Add(-seenAgo), JoinedAt: now.Add(-24 * time.Hour)}
}

func TestChooseTakesTheLeastLoadedHealthyEdge(t *testing.T) {
	paused := edge("e3", 0)
	paused.Paused = true
	for name, c := range map[string]struct {
		edges []Edge
		load  map[string]int
		want  string
	}{
		"least loaded":             {[]Edge{edge("e1", 0), edge("e2", 0)}, map[string]int{"e1": 3, "e2": 1}, "e2"},
		"healthy before loaded":    {[]Edge{edge("e1", time.Hour), edge("e2", 0)}, map[string]int{"e2": 9}, "e2"},
		"a silent one if no other": {[]Edge{edge("e1", time.Hour), paused}, nil, "e1"},
		"none":                     {[]Edge{paused}, nil, ""},
	} {
		if got := Choose(c.edges, c.load, now); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestWhenABotMoves(t *testing.T) {
	with := func(e Edge, f func(*Edge)) Edge { f(&e); return e }
	other := edge("e2", 0)
	for name, c := range map[string]struct {
		cur  Edge
		stay bool
		want string
	}{
		"healthy stays":              {edge("e1", 0), false, ""},
		"silent for nine minutes":    {edge("e1", 9*time.Minute), false, ""},
		"silent for eleven":          {edge("e1", 11*time.Minute), false, "e2"},
		"silent, the owner stays":    {edge("e1", time.Hour), true, ""},
		"paused and silent":          {with(edge("e1", time.Hour), func(e *Edge) { e.Paused = true }), false, ""},
		"draining, even when stayed": {with(edge("e1", 0), func(e *Edge) { e.Draining = true }), true, "e2"},
		"requests out switched off":  {with(edge("e1", 0), func(e *Edge) { e.Out = false }), false, "e2"},
		"removed":                    {edge("e9", 0), true, "e2"},
	} {
		x := Exit{Instance: "i", Edge: "e1", Stay: c.stay}
		if got := Move(x, []Edge{c.cur, other}, nil, now); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := Move(Exit{Edge: "e1"}, []Edge{edge("e1", time.Hour), edge("e2", time.Hour)}, nil, now); got != "" {
		t.Errorf("moved to a silent edge %q", got)
	}
}

func TestAtLeast(t *testing.T) {
	for _, c := range []struct {
		label, min string
		want       bool
	}{{"0.5.0", "0.5.0", true}, {"0.10.0", "0.5.0", true}, {"1.0.0", "0.5.0", true}, {"0.4.9", "0.5.0", false},
		{"0.5.0-rc1", "0.5.0", false}, {"0.5.1-rc1", "0.5.0", true}, {"x", "0.5.0", false}, {"0.5.0", "", false}} {
		if got := AtLeast(c.label, c.min); got != c.want {
			t.Errorf("AtLeast(%q, %q) = %v", c.label, c.min, got)
		}
	}
}
