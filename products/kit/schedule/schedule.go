// Package schedule decides whether an ad button is showing at a moment: a set
// of daily windows in Tehran time, optionally inside a date range. The promo
// bot and every bot that shows its buttons evaluate the same code, so they
// agree to the minute. It is pure: time is always a parameter.
//
// A window that crosses midnight belongs to the day it STARTS: a window on
// Saturday 22:00-02:00 is still active on Sunday 01:00 even when Sunday's bit
// is not set, and is not active on Saturday 01:00 unless Friday's bit is set.
package schedule

import (
	"sort"
	"time"
	_ "time/tzdata" // the zone must exist even on an image without zoneinfo

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// tehran is read-only after start. Iran has had no daylight saving since 2022;
// the fixed offset is only the fallback if the zone cannot be loaded.
var tehran = loadTehran() //nolint:gochecknoglobals // read-only after init; loading the zone per call would hit the disk each time

func loadTehran() *time.Location {
	if l, err := time.LoadLocation("Asia/Tehran"); err == nil {
		return l
	}
	return time.FixedZone("IRST", 3*3600+1800)
}

// Tehran is the zone every window is written in.
func Tehran() *time.Location { return tehran }

// weekHorizon is how far ahead NextChange looks for a window edge: windows
// repeat weekly, so a week and a day sees every edge at least once.
const weekHorizon = 8

// Active reports whether a button with these windows and date range shows at
// now. No windows means all day on every day; startsAt and endsAt (unix ms, 0
// = none) bound it, the end being exclusive.
func Active(ws []linkv1.Window, startsAt, endsAt int64, now time.Time) bool {
	ms := now.UnixMilli()
	if startsAt > 0 && ms < startsAt || endsAt > 0 && ms >= endsAt {
		return false
	}
	if len(ws) == 0 {
		return true
	}
	local := now.In(tehran)
	minute := local.Hour()*60 + local.Minute()
	for _, w := range ws {
		if windowOpen(w, local.Weekday(), minute) {
			return true
		}
	}
	return false
}

func hasDay(w linkv1.Window, d time.Weekday) bool { return w.Days&(1<<d) != 0 }

func windowOpen(w linkv1.Window, day time.Weekday, minute int) bool {
	switch {
	case w.From == w.To:
		return hasDay(w, day)
	case w.From < w.To:
		return hasDay(w, day) && minute >= w.From && minute < w.To
	}
	// crosses midnight: the evening part is on the start day, the morning part
	// on the day after it
	return hasDay(w, day) && minute >= w.From || hasDay(w, (day+6)%7) && minute < w.To
}

// NextChange is the first moment after now at which Active gives another
// answer than it gives at now; false when it never will (no windows or all
// day every day, and no date edge ahead).
func NextChange(ws []linkv1.Window, startsAt, endsAt int64, now time.Time) (time.Time, bool) {
	now = now.Truncate(time.Second)
	cur := Active(ws, startsAt, endsAt, now)
	for _, c := range edges(ws, startsAt, endsAt, now) {
		if Active(ws, startsAt, endsAt, c) != cur {
			return c, true
		}
	}
	return time.Time{}, false
}

// edges lists every moment after now where an answer could change, sorted.
func edges(ws []linkv1.Window, startsAt, endsAt int64, now time.Time) []time.Time {
	var out []time.Time
	for _, ms := range []int64{startsAt, endsAt} {
		if t := time.UnixMilli(ms); ms > 0 && t.After(now) {
			out = append(out, t)
		}
	}
	local := now.In(tehran)
	for off := 0; off < weekHorizon; off++ {
		for _, w := range ws {
			for _, m := range []int{w.From, w.To} {
				t := time.Date(local.Year(), local.Month(), local.Day()+off, 0, m, 0, 0, tehran)
				if t.After(now) {
					out = append(out, t)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}
