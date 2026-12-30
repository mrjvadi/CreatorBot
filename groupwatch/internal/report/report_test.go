package report_test

import (
	"math"
	"testing"
	"time"

	"github.com/mrjvadi/groupwatch/internal/features"
	"github.com/mrjvadi/groupwatch/internal/report"
	"github.com/mrjvadi/groupwatch/internal/score"
	"github.com/mrjvadi/groupwatch/internal/store"
)

func TestMergeAddsSegments(t *testing.T) {
	a := features.Summary{Messages: 3, Useful: 5, Replies: 1, RegularSenders: 1}
	a.Hours[10] = 3
	b := features.Summary{Messages: 4, Useful: 1, Links: 2, RegularSenders: 3}
	b.Hours[10], b.Hours[11] = 1, 3
	m := report.Merge([]features.Summary{a, b})
	if m.Messages != 7 || m.Useful != 6 || m.Links != 2 || m.Replies != 1 || m.RegularSenders != 3 || m.Hours[10] != 4 || m.Hours[11] != 3 {
		t.Errorf("merge = %+v", m)
	}
}

func busy() (features.Summary, store.Facts) {
	s := features.Summary{Messages: 400, Words: 3000, Useful: 1800, Tokens: 1800, DistinctTokens: 900, Replies: 90, ReplyPairs: 40,
		SenderMessages: []int{40, 35, 30, 30, 25, 25, 20, 20, 20, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15}}
	copy(s.Hours[:], []int{2, 1, 0, 0, 0, 2, 8, 20, 30, 40, 40, 30, 30, 30, 30, 30, 30, 30, 20, 20, 15, 10, 6, 6})
	return s, store.Facts{Senders7d: 20}
}

func TestActivityMapsTheScoreOntoTheContract(t *testing.T) {
	s, f := busy()
	ev := report.Activity("777", store.Chat{ID: -1001, Members: 200}, "2026-12-05", s, f)
	if err := ev.Validate(); err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, fc := range ev.Factors {
		sum += fc.Weight
	}
	if math.Abs(sum-1) > 1e-9 || len(ev.Factors) != len(score.Weights()) {
		t.Errorf("weights sum to %v over %d factors", sum, len(ev.Factors))
	}
	if want := score.Compute(score.Report{Summary: s, Members: 200, Senders7d: 20}).Value; ev.Score != want {
		t.Errorf("score = %d, want %d", ev.Score, want)
	}
	if ev.ReplyShare != 90.0/400 || ev.Messages != 400 || ev.Senders7d != 20 {
		t.Errorf("report = %+v", ev)
	}
}

func TestEachReasonLandsOnItsFactor(t *testing.T) {
	s, f := busy()
	f.Joiners, f.NewIDs, f.NeverSpoke, f.Bots = 100, 90, 95, 30 // a crowd of fresh, silent accounts and bots
	f.CrossGroup = 18
	ev := report.Activity("777", store.Chat{ID: -1001, Members: 200}, "2026-12-05", s, f)
	if err := ev.Validate(); err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, fc := range ev.Factors {
		if fc.Reason != "" {
			reasons[fc.Key] = fc.Reason
		}
	}
	if reasons[score.Members] == "" || reasons[score.CrossGroup] != score.ReasonSharedUsers {
		t.Errorf("factor reasons = %v (all %v)", reasons, ev.Reasons)
	}
	if ev.BotShare != 0.15 || ev.SilentJoiners != 0.95 {
		t.Errorf("shares: bots %v silent %v", ev.BotShare, ev.SilentJoiners)
	}
}

func TestDaysAreTehranDays(t *testing.T) {
	// 21:00 UTC on 5 Dec is 00:30 on 6 Dec in Tehran (UTC+3:30).
	at := mustParse(t, "2026-12-05T21:00:00Z")
	if got := report.DayOf(at); got != "2026-12-06" {
		t.Errorf("day = %s", got)
	}
}

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}
