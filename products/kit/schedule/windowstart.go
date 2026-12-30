package schedule

import (
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// WindowStart is when the stretch of time that holds now began: the latest
// moment, up to a week back, at which Active turned true and stayed true until
// now. With no windows the day is one stretch and it began at Tehran midnight.
// false when nothing is active at now. A rotation counts its minutes from
// here, so "banner B after thirty minutes" means thirty minutes into the
// window, whatever day it is.
func WindowStart(ws []linkv1.Window, now time.Time) (time.Time, bool) {
	now = now.Truncate(time.Second)
	if !Active(ws, 0, 0, now) {
		return time.Time{}, false
	}
	local := now.In(tehran)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, tehran)
	if len(ws) == 0 {
		return midnight, true
	}
	best := time.Time{}
	for off := 0; off > -weekHorizon; off-- {
		for _, w := range ws {
			t := midnight.AddDate(0, 0, off).Add(time.Duration(w.From) * time.Minute)
			if t.After(now) || !t.After(best) || !Active(ws, 0, 0, t) {
				continue
			}
			if next, ok := NextChange(ws, 0, 0, t); !ok || next.After(now) {
				best = t
			}
		}
	}
	if best.IsZero() {
		return midnight, true // active all week without a visible edge
	}
	return best, true
}
