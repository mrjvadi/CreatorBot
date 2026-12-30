package score

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mrjvadi/groupwatch/internal/features"
)

// lively is a real-looking group: 1,200 members, 150 talkers a week, a
// day-shaped hour profile, replies, varied words.
func lively() Report {
	senders := make([]int, 90)
	for i := range senders {
		senders[i] = 1 + (90-i)/6 // a long tail, mild inequality
	}
	total := 0
	for _, c := range senders {
		total += c
	}
	r := Report{
		Summary: features.Summary{
			Messages: total, SenderMessages: senders,
			Hours:  [24]int{2, 1, 0, 0, 0, 1, 3, 8, 14, 18, 20, 22, 20, 18, 16, 18, 22, 26, 30, 34, 36, 28, 14, 6},
			Useful: total * 5, Words: total * 7, Tokens: total * 5, DistinctTokens: total * 3,
			Duplicates: total / 40, Links: total / 25, Forwards: total / 30, MediaOnly: total / 12,
			Replies: total / 4, ReplyPairs: 60, RegularSenders: 1,
		},
		Members: 1200, Senders7d: 150, Bots: 4, Deleted: 18,
		Joiners: 80, NewIDs: 6, JoinWaves: 0, NeverSpoke: 30, CrossGroup: 8,
	}
	r.Hours = fitHours(r.Hours, total)
	return r
}

func fitHours(h [24]int, total int) [24]int {
	var sum int
	for _, c := range h {
		sum += c
	}
	for i := range h {
		h[i] = h[i] * total / sum
	}
	return h
}

func TestLivelyGroupScoresHigh(t *testing.T) {
	s := Compute(lively())
	if s.Value < 75 || s.Label != Trusted {
		t.Fatalf("lively group: %d %s reasons=%v factors=%+v", s.Value, s.Label, s.Reasons, s.Factors)
	}
	if len(s.Reasons) != 0 {
		t.Fatalf("a healthy group has no reasons: %v", s.Reasons)
	}
}

func TestBigGroupWithFewTalkersLosesActiveRatio(t *testing.T) {
	r := lively()
	r.Members, r.Senders7d = 60000, 150 // 0.25% talk
	s := Compute(r)
	if !slices.Contains(s.Reasons, ReasonLowActiveRatio) {
		t.Fatalf("reasons=%v", s.Reasons)
	}
	if f := factor(s, ActiveRatio); f.Sub > 0.05 {
		t.Fatalf("active_ratio sub=%v", f.Sub)
	}
	if s.Value >= Compute(lively()).Value-20 {
		t.Fatalf("a crowd that does not speak must lose at least 20 points: %d", s.Value)
	}
}

func TestSpamForwardFarmScoresLow(t *testing.T) {
	senders := []int{300, 250, 40, 5, 5, 3, 2}
	r := Report{
		Summary: features.Summary{
			Messages: 605, SenderMessages: senders,
			Hours:  [24]int{25, 25, 25, 26, 25, 25, 25, 25, 26, 25, 25, 25, 25, 25, 25, 26, 25, 25, 25, 25, 25, 25, 26, 25},
			Useful: 400, Words: 900, Tokens: 400, DistinctTokens: 40,
			Duplicates: 350, Links: 420, Forwards: 380, MediaOnly: 100,
			Replies: 4, ReplyPairs: 2, RegularSenders: 2,
		},
		Members: 5000, Senders7d: 9, Bots: 400, Deleted: 600,
		Joiners: 900, NewIDs: 700, JoinWaves: 6, NeverSpoke: 880, CrossGroup: 8,
	}
	s := Compute(r)
	if s.Value >= 20 || s.Label != HighRisk {
		t.Fatalf("spam farm: %d %s %v", s.Value, s.Label, s.Reasons)
	}
	for _, want := range []string{ReasonDuplicates, ReasonLinkForwardFlood, ReasonNoConversation, ReasonBotMembers,
		ReasonJoinWaves, ReasonSilentJoiners, ReasonSharedUsers, ReasonLowActiveRatio} {
		if !slices.Contains(s.Reasons, want) {
			t.Errorf("missing reason %s in %v", want, s.Reasons)
		}
	}
}

// A ring of bots: built through the real feature pipeline, not by hand.
func TestBotRingScoresLow(t *testing.T) {
	base := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	d := features.NewDay(nil)
	for bot := int64(1); bot <= 10; bot++ {
		for i := 0; i < 24; i++ { // every hour on the dot, a monologue
			at := base.Add(time.Duration(i)*time.Hour + time.Duration(bot)*time.Second)
			d.Add(features.Extract(features.Message{Sender: bot, At: at, Text: "قیمت ارز دیجیتال امروز بالا رفت"}))
		}
	}
	r := Report{Summary: d.Summary(), Members: 400, Senders7d: 10, Bots: 12, CrossGroup: 9}
	s := Compute(r)
	if s.Value >= 40 {
		t.Fatalf("bot ring: %d %s %v %+v", s.Value, s.Label, s.Reasons, s.Factors)
	}
	for _, want := range []string{ReasonFixedIntervals, ReasonFlatHours, ReasonNoConversation, ReasonDuplicates} {
		if !slices.Contains(s.Reasons, want) {
			t.Errorf("missing reason %s in %v", want, s.Reasons)
		}
	}
}

func TestTooLittleDataIsNeutral(t *testing.T) {
	r := lively()
	r.Messages = MinMessages - 1
	s := Compute(r)
	if s.Value != NeutralScore || !slices.Equal(s.Reasons, []string{ReasonFewMessages}) {
		t.Fatalf("%+v", s)
	}
	if s := Compute(Report{}); s.Value != NeutralScore {
		t.Fatalf("empty report: %+v", s)
	}
}

func TestWeightsSumTo100AndEveryFactorIsScored(t *testing.T) {
	var sum float64
	seen := map[string]bool{}
	for _, w := range Weights() {
		sum += w.Weight
		seen[w.Factor] = true
	}
	if sum != 100 || len(seen) != len(Weights()) {
		t.Fatalf("weights sum=%v distinct=%d", sum, len(seen))
	}
	s := Compute(lively())
	if len(s.Factors) != len(Weights()) {
		t.Fatalf("factors=%d", len(s.Factors))
	}
	var pts float64
	for _, f := range s.Factors {
		pts += f.Points
		if f.Sub < 0 || f.Sub > 1 {
			t.Errorf("%s sub out of range: %v", f.Factor, f.Sub)
		}
	}
	if int(math.Round(pts)) != s.Value {
		t.Fatalf("points %v != value %d", pts, s.Value)
	}
}

func TestGiniAndEntropy(t *testing.T) {
	if g := gini([]int{5, 5, 5, 5}); math.Abs(g) > 1e-9 {
		t.Errorf("equal senders gini=%v", g)
	}
	if g := gini([]int{0, 0, 0, 100}); g < 0.7 {
		t.Errorf("one talker gini=%v", g)
	}
	if e := hourEntropy([24]int{10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10}); math.Abs(e-1) > 1e-9 {
		t.Errorf("flat entropy=%v", e)
	}
	var one [24]int
	one[9] = 50
	if e := hourEntropy(one); e != 0 {
		t.Errorf("single hour entropy=%v", e)
	}
}

func TestLabels(t *testing.T) {
	for v, want := range map[int]string{100: Trusted, 70: Trusted, 69: Normal, 40: Normal, 39: Suspicious, 20: Suspicious, 19: HighRisk, 0: HighRisk} {
		if got := LabelOf(v); got != want {
			t.Errorf("LabelOf(%d)=%s want %s", v, got, want)
		}
	}
}

// Score and Report carry numbers and keys only, never message text.
func TestReportAndScoreHoldNoText(t *testing.T) {
	check := func(typ reflect.Type) {
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if f.Type.Kind() == reflect.String && f.Name != "Factor" && f.Name != "Label" {
				t.Errorf("%s.%s is a string", typ.Name(), f.Name)
			}
		}
	}
	check(reflect.TypeOf(Report{}))
	check(reflect.TypeOf(features.Summary{}))
}

func factor(s Score, name string) FactorScore {
	for _, f := range s.Factors {
		if f.Factor == name {
			return f
		}
	}
	return FactorScore{}
}
