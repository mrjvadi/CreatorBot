package trust

import (
	"reflect"
	"testing"
)

func TestAQuietBotIsNeutralAndNeverHeld(t *testing.T) {
	score, reasons := Score(Stats{Joins: 3, Short: 3})
	if score != Neutral || !reflect.DeepEqual(reasons, []string{ReasonFewJoins}) {
		t.Fatalf("got %d %v", score, reasons)
	}
	if Hold(score, 100, reasons) {
		t.Fatal("a neutral score was held")
	}
}

func TestRealMembersScoreHighAndALoopScoresLow(t *testing.T) {
	// A month of real traffic: 200 joins, spread out, a few leave.
	good := Stats{Joins: 200, Left: 30, Short: 4, UnderDay: 12, MaxBurst: 9, Farmers: 2, Inside: 170}
	score, reasons := Score(good)
	if score < 85 || len(reasons) != 0 {
		t.Fatalf("real traffic: %d %v", score, reasons)
	}
	if Label(score) != Trusted || Hold(score, 40, reasons) {
		t.Fatalf("real traffic held or mislabelled: %s", Label(score))
	}

	// A join/leave loop: 200 joins in two bursts, nearly all gone within
	// minutes, the same accounts doing it on other bots too.
	loop := Stats{Joins: 200, Left: 196, Short: 180, UnderDay: 196, MaxBurst: 110, Farmers: 150, Inside: 4}
	score, reasons = Score(loop)
	if score > 10 {
		t.Fatalf("loop scored %d", score)
	}
	want := []string{ReasonFarmUsers, ReasonLowRetention, ReasonMassJoin, ReasonShortStays}
	if !reflect.DeepEqual(reasons, want) {
		t.Fatalf("loop reasons %v, want %v", reasons, want)
	}
	if Label(score) != HighRisk || !Hold(score, 40, reasons) {
		t.Fatalf("loop not held: %d %s", score, Label(score))
	}

	// One bad signal alone does not sink a bot: a burst after a big post,
	// with everyone staying, is normal.
	viral := Stats{Joins: 200, Left: 10, Short: 2, UnderDay: 6, MaxBurst: 120, Farmers: 0, Inside: 190}
	score, reasons = Score(viral)
	if score < 70 || !reflect.DeepEqual(reasons, []string{ReasonMassJoin}) {
		t.Fatalf("viral post: %d %v", score, reasons)
	}
	if Hold(score, 40, reasons) {
		t.Fatal("a viral post was held")
	}
}

func TestTheThresholdIsTheOperators(t *testing.T) {
	churny := Stats{Joins: 100, Left: 70, Short: 20, UnderDay: 60, MaxBurst: 8, Farmers: 3}
	score, reasons := Score(churny)
	if Label(score) != Suspicious && Label(score) != Normal {
		t.Fatalf("churny: %d %s %v", score, Label(score), reasons)
	}
	if Hold(score, 0, reasons) {
		t.Fatal("hold below 0 held something")
	}
	if !Hold(score, 100, reasons) {
		t.Fatal("hold below 100 held nothing")
	}
}

func TestAFloodOfCappedViewsLowersTheScoreAndEvenAThinBotIsHeld(t *testing.T) {
	calm := Stats{Views: 100, ViewsFlagged: 5}
	if s, r := Score(calm); s != Neutral || Hold(s, 40, r) {
		t.Fatalf("calm: %d %v", s, r)
	}
	flood := Stats{Views: 100, ViewsFlagged: 60}
	s, r := Score(flood)
	if s != Neutral-FloodPenalty || !Hold(s, 40, r) {
		t.Fatalf("flood: %d %v", s, r)
	}
	if few, _ := Score(Stats{Views: 10, ViewsFlagged: 10}); few != Neutral {
		t.Fatalf("ten views are noise, got %d", few)
	}
}
