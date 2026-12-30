package alert_test

import (
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/store"
)

func byKey(r alert.Result) map[string]alert.Condition {
	out := map[string]alert.Condition{}
	for _, c := range r.Conditions {
		out[c.Key] = c
	}
	return out
}

func TestTheEdgeServersProblems(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	h := &creatorv1.EdgeHealth{
		Edges: []creatorv1.EdgeHealthItem{
			{ID: "e1", Name: "one", Address: "203.0.113.1", State: creatorv1.EdgeNotAnswering},
			{ID: "e2", Name: "two", State: creatorv1.EdgeConnected, KeyChanged: now.Add(-time.Hour)},
			{ID: "e3", Name: "three", State: creatorv1.EdgePaused, KeyChanged: now.Add(-48 * time.Hour)},
		},
		MainKeyChanged: now.Add(-time.Minute),
		Records: []creatorv1.DNSRecord{
			{Name: "edge.example.com", Type: "A", Want: []string{"203.0.113.2"}, Seen: []string{"203.0.113.1", "203.0.113.2"}, State: "wrong"},
			{Name: "e2.example.com", Type: "A", Want: []string{"203.0.113.2"}, State: "unknown"},
		},
		Certificate: creatorv1.EdgeCertificate{Host: "shop.example.com", Expires: now.Add(72 * time.Hour)},
		NoExit:      3,
	}
	got := byKey(alert.Evaluate(alert.World{Now: now, Since: now, Edges: h}))
	for _, k := range []string{"edge:e1", "edge_key:e2", "edge_key:main", "edge_dns:edge.example.com:A", "edge_cert:shop.example.com", "edge_exit"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
	if len(got) != 7 || !got["edge_dns:e2.example.com:A"].Keep {
		t.Errorf("conditions: %v", got)
	}
	if a := got["edge_dns:edge.example.com:A"].Args; a["remove"] != "203.0.113.1" || a["add"] != "-" {
		t.Errorf("record: %v", a)
	}
}

func TestKeptPaymentCallsAreReportedWhenLateLostOrRefused(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	item := func(id string, in creatorv1.EdgeInbox) creatorv1.EdgeHealthItem {
		return creatorv1.EdgeHealthItem{ID: id, Name: id, State: creatorv1.EdgeConnected, Inbox: &in}
	}
	h := &creatorv1.EdgeHealth{Edges: []creatorv1.EdgeHealthItem{
		item("e1", creatorv1.EdgeInbox{Waiting: 1, Oldest: now.Add(-16 * time.Minute), OldestHost: "a.example.com"}),
		item("e2", creatorv1.EdgeInbox{Waiting: 3, Oldest: now.Add(-time.Minute), LastGivenUp: now.Add(-25 * time.Hour)}),
		item("e3", creatorv1.EdgeInbox{LastGivenUp: now.Add(-time.Hour), LastGivenUpHost: "b.example.com",
			LastRefused: now.Add(-time.Hour), LastRefusedHost: "b.example.com"}),
		{ID: "e4", State: creatorv1.EdgeConnected}, // an edge without the inbox
	}}
	got := byKey(alert.Evaluate(alert.World{Now: now, Since: now, Edges: h}))
	if len(got) != 3 || got["edge_inbox:e1"].Args["host"] != "a.example.com" ||
		got["edge_lost:e3"].Args["time"] != "2026-06-01 11:00 UTC" || got["edge_full:e3"].Args["host"] != "b.example.com" {
		t.Fatalf("%v", got)
	}
}

func TestEdgeAlertsStayWhileCreatorCannotBeAsked(t *testing.T) {
	open := []store.Alert{{Key: "edge:e1", Alert: monitorv1.Alert{ID: 1, Kind: alert.KindEdge, Args: map[string]string{}}}}
	off := func(string) bool { return false }
	if c := alert.Reconcile(open, alert.Evaluate(alert.World{Now: time.Now()}), off, nil); len(c.Close) != 0 {
		t.Fatalf("closed while unknown: %+v", c.Close)
	}
	known := alert.Evaluate(alert.World{Now: time.Now(), Edges: &creatorv1.EdgeHealth{}})
	if c := alert.Reconcile(open, known, off, nil); len(c.Close) != 1 {
		t.Fatalf("not closed once it is back: %+v", c)
	}
}
