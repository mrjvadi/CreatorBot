// Package trust scores a bot's traffic: is what it sends into sponsors'
// channels people, or a loop? It is the useful core of communitySystem's
// fraud-engine, rewritten without Mongo: every signal comes from the
// memberships the ads service already keeps, nothing is stored but the
// result, and every score carries the reasons for it (a number nobody can
// explain is a number nobody will act on).
//
// The score decides one thing: whether a bot's daily payout is paid or
// held for the operator (AD-07). It never blocks placements or charges
// anyone; a held payout is released or voided by a person.
package trust

import "sort"

// Stats is what the store counts for one bot over the scoring window.
type Stats struct {
	Joins    int // memberships that joined in the window
	Left     int // of those, how many have left
	Short    int // of those, how many left within ShortStay
	UnderDay int // of those, how many left within a day
	MaxBurst int // the most joins in any one BurstBucket
	Farmers  int // joiners who have ≥ FarmThreshold short stays anywhere on the platform
	Inside   int // members inside right now

	Views        int // view-ad showings in the window
	ViewsFlagged int // of those, how many tripped a sanity cap
}

// Windows and thresholds the store uses to count; here so the score and
// the query agree on what "short" means.
const (
	ShortStaySeconds   = 10 * 60    // left within ten minutes: a loop, not a member
	BurstBucketSeconds = 10 * 60    // joins per ten minutes
	FarmThreshold      = 3          // short stays across the platform before a user counts as a farmer
	WindowSeconds      = 30 * 86400 // how far back the score looks
	MinJoins           = 5          // below this the score is neutral: nothing to judge
)

// Labels, from communitySystem, so the hub reads the same words.
const (
	Trusted    = "trusted"    // ≥ 70
	Normal     = "normal"     // ≥ 40
	Suspicious = "suspicious" // ≥ 20
	HighRisk   = "high_risk"  // < 20
)

// Reasons are keys the hub translates; a score explains itself with them.
const (
	ReasonFewJoins     = "few_joins"     // not enough traffic to judge
	ReasonShortStays   = "short_stays"   // many leave within minutes
	ReasonLowRetention = "low_retention" // most leave within a day
	ReasonMassJoin     = "mass_join"     // joins arrive in bursts
	ReasonFarmUsers    = "farm_users"    // joiners are quick-leavers elsewhere too
	ReasonViewFlood    = "view_flood"    // many view ads tripped the per-bot caps
)

// Neutral is the score of a bot with too little traffic to judge: never
// held, never trusted.
const Neutral = 60

// Score rates a bot 0..100 from its stats and says why. Four factors, each
// worth a fixed part of the whole, so no single signal decides alone —
// but a bot that fails all four ends at zero.
func Score(s Stats) (int, []string) {
	score, reasons := joinScore(s)
	return withViews(score, reasons, s)
}

func joinScore(s Stats) (int, []string) {
	if s.Joins < MinJoins {
		return Neutral, []string{ReasonFewJoins}
	}
	var reasons []string
	joins := float64(s.Joins)

	// Retention (35): the share of joiners who did not leave within a day.
	kept := 1 - float64(s.UnderDay)/joins
	retention := int(35 * kept)
	if kept < 0.5 {
		reasons = append(reasons, ReasonLowRetention)
	}

	// Short stays (25): a loop joins, is counted, and leaves in minutes.
	shortRatio := float64(s.Short) / joins
	short := steps(shortRatio, []step{{0.05, 25}, {0.15, 18}, {0.30, 10}, {0.50, 4}})
	if shortRatio > 0.30 {
		reasons = append(reasons, ReasonShortStays)
	}

	// Bursts (20): real members arrive when a post goes out, but not half
	// of a month's joins in ten minutes. Under 20 joins a burst is noise.
	burst := 20
	if s.Joins >= 20 {
		burstRatio := float64(s.MaxBurst) / joins
		burst = steps(burstRatio, []step{{0.10, 20}, {0.25, 14}, {0.50, 6}})
		if burstRatio > 0.25 {
			reasons = append(reasons, ReasonMassJoin)
		}
	}

	// Farmers (20): the same accounts leaving quickly across many bots.
	farmRatio := float64(s.Farmers) / joins
	farm := steps(farmRatio, []step{{0, 20}, {0.05, 14}, {0.20, 6}})
	if farmRatio > 0.05 {
		reasons = append(reasons, ReasonFarmUsers)
	}

	score := retention + short + burst + farm
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	sort.Strings(reasons)
	return score, reasons
}

// Label names a score.
func Label(score int) string {
	switch {
	case score >= 70:
		return Trusted
	case score >= 40:
		return Normal
	case score >= 20:
		return Suspicious
	}
	return HighRisk
}

// Hold says whether a payout at this score waits for the operator: below
// the threshold, and never for a neutral (too little data) score.
func Hold(score, holdBelow int, reasons []string) bool {
	flood := false
	for _, r := range reasons {
		flood = flood || r == ReasonViewFlood
	}
	for _, r := range reasons {
		// Too little traffic to judge never holds — unless the traffic we do
		// have is a flood of capped views, which is judgement enough.
		if r == ReasonFewJoins && !flood {
			return false
		}
	}
	return score < holdBelow
}

type step struct {
	upTo  float64
	worth int
}

// steps returns the worth of the first step the ratio fits under, or zero
// past the last.
func steps(ratio float64, table []step) int {
	for _, st := range table {
		if ratio <= st.upTo {
			return st.worth
		}
	}
	return 0
}
