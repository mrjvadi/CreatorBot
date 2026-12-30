package trust

import "sort"

// View-ad signals. A bot that shows ads faster or more often than a person
// could read them trips the caps in the service; those views are recorded as
// flagged and never paid. Here the flagged share lowers the bot's score, so
// the operator sees (and holds) a bot whose traffic is mostly a flood.
const (
	MinViews          = 20 // below this the flagged share is noise
	FloodRatioPercent = 10 // flagged views, in percent of all, past which a bot is a flooder
	FloodPenalty      = 40 // points taken off
)

// withViews lowers a score for a flood of capped views.
func withViews(score int, reasons []string, s Stats) (int, []string) {
	if s.Views < MinViews || s.ViewsFlagged*100 <= s.Views*FloodRatioPercent {
		return score, reasons
	}
	score -= FloodPenalty
	if score < 0 {
		score = 0
	}
	reasons = append(reasons, ReasonViewFlood)
	sort.Strings(reasons)
	return score, reasons
}
