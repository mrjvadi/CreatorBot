package trust

import (
	"fmt"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// humans builds n people who each joined once, after varied delays and at
// varied hours — what an honest channel looks like.
func humans(n int) ([]Obs, map[int64][]Obs) {
	var joins []Obs
	by := map[int64][]Obs{}
	for i := range n {
		posted := t0.Add(time.Duration(i) * 7 * time.Hour)
		delay := time.Duration(20+(i*97)%900) * time.Second
		o := Obs{User: int64(1000 + i), PostedAt: posted, ClickedAt: posted.Add(delay)}
		joins = append(joins, o)
		by[o.User] = []Obs{o}
	}
	return joins, by
}

func goodStats(n int) Stats { return Stats{Joins: n, MaxBurst: 1} }

func reasonKeys(rs []Reason) map[string]bool {
	m := map[string]bool{}
	for _, r := range rs {
		m[r.Key] = true
	}
	return m
}

func TestHonestHumansStayTrusted(t *testing.T) {
	joins, by := humans(30)
	r := Assess(Input{Kind: KindChannel, Stats: goodStats(30), Joins: joins, ByUser: by, Activity: -1, Reach: -1})
	if r.Label != Trusted || r.Score < 70 || len(r.Reasons) != 0 {
		t.Fatalf("honest channel: %+v", r)
	}
	if Target(r.Score) != 1 {
		t.Fatalf("honest source should keep q at 1, target %v", Target(r.Score))
	}
}

func TestInstantClickersLowerTheScore(t *testing.T) {
	var joins []Obs
	by := map[int64][]Obs{}
	for i := range 20 {
		posted := t0.Add(time.Duration(i) * time.Hour)
		o := Obs{User: int64(i + 1), PostedAt: posted, ClickedAt: posted.Add(2 * time.Second), Thin: true}
		joins = append(joins, o)
		by[o.User] = []Obs{o}
	}
	r := Assess(Input{Kind: KindChannel, Stats: goodStats(20), Joins: joins, ByUser: by, Activity: -1, Reach: -1})
	keys := reasonKeys(r.Reasons)
	if !keys[ReasonInstantClicks] || !keys[ReasonThinAccounts] || !Blocked(r.Label) {
		t.Fatalf("instant thin clickers: %+v", r)
	}
}

func TestFixedThirtySecondClickerIsFlaggedPerUser(t *testing.T) {
	var obs []Obs
	for i := range 6 {
		posted := t0.Add(time.Duration(i) * 5 * time.Hour)
		jitter := time.Duration(i%3-1) * time.Second // 30s ± 1s
		obs = append(obs, Obs{User: 9, PostedAt: posted, ClickedAt: posted.Add(30*time.Second + jitter)})
	}
	f := Flags(obs)
	if !f.FixedDelay || f.Instant != 0 {
		t.Fatalf("flags: %+v", f)
	}
	// Four clickers like that make a source that pays little.
	var joins []Obs
	by := map[int64][]Obs{}
	for u := int64(1); u <= 4; u++ {
		var mine []Obs
		for _, o := range obs {
			o.User = u
			mine = append(mine, o)
		}
		by[u] = mine
		joins = append(joins, mine...)
	}
	r := Assess(Input{Kind: KindBot, Stats: goodStats(len(joins)), Joins: joins, ByUser: by, Activity: -1, Reach: -1})
	if !reasonKeys(r.Reasons)[ReasonFixedDelay] {
		t.Fatalf("fixed delay not reported: %+v", r)
	}
	score, reasons := UserScore(UserInput{Obs: obs})
	if score >= 100 || !reasonKeys(reasons)[ReasonFixedDelay] {
		t.Fatalf("user score for a timer: %d %+v", score, reasons)
	}
}

func TestSameHourUser(t *testing.T) {
	var obs []Obs
	for i := range 6 {
		obs = append(obs, Obs{User: 5, PostedAt: t0.AddDate(0, 0, i).Add(-time.Duration(30+i*40) * time.Second), ClickedAt: t0.AddDate(0, 0, i)})
	}
	if f := Flags(obs); !f.SameHour {
		t.Fatalf("same hour not seen: %+v", f)
	}
	// Spread over the day: not flagged.
	var spread []Obs
	for i := range 6 {
		spread = append(spread, Obs{User: 5, ClickedAt: t0.Add(time.Duration(i*4) * time.Hour)})
	}
	if f := Flags(spread); f.SameHour {
		t.Fatalf("a spread of hours was flagged: %+v", f)
	}
}

func TestHonestVariedReactionIsNotFixed(t *testing.T) {
	var obs []Obs
	for i, d := range []int{12, 95, 340, 41, 800, 27} {
		posted := t0.Add(time.Duration(i) * 30 * time.Hour)
		obs = append(obs, Obs{User: 1, PostedAt: posted, ClickedAt: posted.Add(time.Duration(d) * time.Second)})
	}
	if f := Flags(obs); f.FixedDelay || f.SameHour {
		t.Fatalf("a person was flagged: %+v", f)
	}
	if s, rs := UserScore(UserInput{Obs: obs}); s != 100 || len(rs) != 0 {
		t.Fatalf("honest user: %d %+v", s, rs)
	}
}

func TestQualityDeclinesGraduallyNotAtOnce(t *testing.T) {
	q := 1.0
	var path []float64
	for range 8 {
		q = NextQ(q, 20) // the worst score, every day
		path = append(path, q)
	}
	if path[0] != 0.7 || path[1] != 0.49 {
		t.Fatalf("first days should be 0.7, 0.49: %v", path)
	}
	for i := 1; i < len(path); i++ {
		if path[i] >= path[i-1] {
			t.Fatalf("q must keep falling: %v", path)
		}
	}
	if path[7] > 0.1 || path[0] < 0.5 {
		t.Fatalf("not gradual enough or not far enough: %v", path)
	}
	// And recovers the same way.
	if got := NextQ(0.49, 70); got <= 0.49 || got >= 1 {
		t.Fatalf("recovery: %v", got)
	}
	if Target(45) != 0.5 || Target(70) != 1 || Target(20) != 0 || Target(90) != 1 || Target(0) != 0 {
		t.Fatal("target line")
	}
}

func TestFewJoinsIsNeutralAndNotJudged(t *testing.T) {
	r := Assess(Input{Kind: KindChannel, Stats: goodStats(2), Activity: -1, Reach: -1})
	if r.Judged || r.Score != Neutral {
		t.Fatalf("too little to judge: %+v", r)
	}
}

func TestCountSpikes(t *testing.T) {
	mk := func(counts ...int) []Sample {
		var s []Sample
		for i, c := range counts {
			s = append(s, Sample{At: t0.Add(time.Duration(i) * time.Hour), Members: c})
		}
		return s
	}
	if n := CountSpikes(mk(1000, 1010, 1500, 1480, 1100, 1105)); n != 1 {
		t.Fatalf("a jump that fell back is one spike, got %d", n)
	}
	if n := CountSpikes(mk(1000, 1010, 1500, 1520, 1540, 1560)); n != 0 {
		t.Fatalf("growth that stayed is no spike, got %d", n)
	}
	r := Assess(Input{Kind: KindChannel, Stats: goodStats(30), Samples: mk(1000, 1500, 1050, 1600, 1100, 1700, 1150), Activity: -1, Reach: -1})
	if !reasonKeys(r.Reasons)[ReasonCountSpikes] {
		t.Fatalf("spikes not in reasons: %+v", r)
	}
}

func TestGroupActivityIsAFactor(t *testing.T) {
	joins, by := humans(30)
	good := Assess(Input{Kind: KindGroup, Stats: goodStats(30), Joins: joins, ByUser: by, Activity: 90, Reach: -1})
	bad := Assess(Input{Kind: KindGroup, Stats: goodStats(30), Joins: joins, ByUser: by, Activity: 10, Reach: -1})
	if bad.Score >= good.Score || !reasonKeys(bad.Reasons)[ReasonLowActivity] {
		t.Fatalf("activity should matter: good %+v bad %+v", good, bad)
	}
	// A group still measuring has only its activity score.
	only := Assess(Input{Kind: KindGroup, Stats: Stats{}, Activity: 62, Reach: -1})
	if only.Score != 62 || !only.Judged {
		t.Fatalf("measuring group: %+v", only)
	}
}

func TestUserScoreCombinations(t *testing.T) {
	if s, _ := UserScore(UserInput{Banned: true}); s != 0 {
		t.Fatal("banned user must score 0")
	}
	var obs []Obs
	for i := range 6 {
		posted := t0.AddDate(0, 0, i)
		obs = append(obs, Obs{User: 3, PostedAt: posted, ClickedAt: posted.Add(2 * time.Second), Thin: true})
	}
	s, rs := UserScore(UserInput{Obs: obs, ShortStays: 4})
	if Label(s) != HighRisk && !Blocked(Label(s)) {
		t.Fatalf("a machine-like farmer must be suspicious: %d %+v", s, rs)
	}
	if fmt.Sprint(len(rs)) == "0" {
		t.Fatal("reasons are kept")
	}
}
