package schedule

import (
	"math/rand"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

const (
	sun = 1 << iota
	mon
	tue
	wed
	thu
	fri
	sat
	all = 0x7f
)

// at builds a Tehran-local moment; 2026-12-12 is a Saturday.
func at(day, hh, mm int) time.Time { return time.Date(2026, 12, day, hh, mm, 0, 0, Tehran()) }

func ms(t time.Time) int64 { return t.UnixMilli() }

func TestWindowsFollowTheirMinutesAndDays(t *testing.T) {
	night := []linkv1.Window{{Days: sat, From: 22 * 60, To: 2 * 60}} // Saturday evening into Sunday morning
	day := []linkv1.Window{{Days: mon | tue, From: 9 * 60, To: 17 * 60}}
	allDay := []linkv1.Window{{Days: wed, From: 300, To: 300}}
	cases := []struct {
		name string
		ws   []linkv1.Window
		now  time.Time
		want bool
	}{
		{"no windows is always on", nil, at(12, 3, 0), true},
		{"inside a day window", day, at(14, 12, 0), true}, // 2026-12-14 is Monday
		{"the start minute is in", day, at(14, 9, 0), true},
		{"the end minute is out", day, at(14, 17, 0), false},
		{"one minute before the end is in", day, at(14, 16, 59), true},
		{"a day without its bit is out", day, at(13, 12, 0), false},
		{"midnight crossing: evening on the start day", night, at(12, 23, 0), true},
		{"midnight crossing: morning belongs to the start day", night, at(13, 1, 59), true},
		{"midnight crossing: the end minute is out", night, at(13, 2, 0), false},
		{"23:59 to 00:00 stays inside across the date change", night, at(12, 23, 59), true},
		{"the morning after a day without the start bit is out", night, at(12, 1, 0), false},
		{"the evening of the day after the start day is out", night, at(13, 23, 0), false},
		{"equal from and to is the whole day", allDay, at(16, 4, 0), true}, // Wednesday
		{"the whole day still needs its day bit", allDay, at(15, 4, 0), false},
		{"several windows: any one opens it", append(append([]linkv1.Window{}, day...), night...), at(12, 23, 30), true},
	}
	for _, c := range cases {
		if got := Active(c.ws, 0, 0, c.now); got != c.want {
			t.Errorf("%s: got %v at %s", c.name, got, c.now)
		}
	}
}

func TestTheDateRangeBoundsEverything(t *testing.T) {
	start, end := at(12, 10, 0), at(12, 20, 0)
	cases := []struct {
		now  time.Time
		want bool
	}{{start.Add(-time.Millisecond), false}, {start, true}, {end.Add(-time.Millisecond), true}, {end, false}}
	for _, c := range cases {
		if got := Active(nil, ms(start), ms(end), c.now); got != c.want {
			t.Errorf("%s: got %v", c.now, got)
		}
	}
	if Active([]linkv1.Window{{Days: all, From: 0, To: 0}}, 0, ms(start), end) {
		t.Error("an end date in the past must stop a window that is open")
	}
}

func TestTehranIsPlusThreeThirty(t *testing.T) {
	_, off := time.Date(2026, 7, 1, 12, 0, 0, 0, Tehran()).Zone()
	if off != 3*3600+1800 {
		t.Fatalf("offset %d", off)
	}
	utc := time.Date(2026, 12, 12, 18, 30, 0, 0, time.UTC) // 22:00 Tehran
	if !Active([]linkv1.Window{{Days: sat, From: 22 * 60, To: 23 * 60}}, 0, 0, utc) {
		t.Error("the window is written in Tehran time, whatever zone now is in")
	}
}

func TestNextChangeIsTheNextEdgeThatFlipsTheAnswer(t *testing.T) {
	ws := []linkv1.Window{{Days: sat, From: 22 * 60, To: 2 * 60}}
	got, ok := NextChange(ws, 0, 0, at(12, 12, 0))
	if !ok || !got.Equal(at(12, 22, 0)) {
		t.Fatalf("opens at %v %v", got, ok)
	}
	got, ok = NextChange(ws, 0, 0, at(12, 23, 0))
	if !ok || !got.Equal(at(13, 2, 0)) {
		t.Fatalf("closes at %v %v", got, ok)
	}
	if _, ok := NextChange(nil, 0, 0, at(12, 0, 0)); ok {
		t.Error("an ad with no windows and no dates never changes")
	}
	if _, ok := NextChange([]linkv1.Window{{Days: all, From: 5, To: 5}}, 0, 0, at(12, 0, 0)); ok {
		t.Error("all day on every day never changes")
	}
	got, ok = NextChange(nil, 0, ms(at(20, 0, 0)), at(12, 0, 0))
	if !ok || !got.Equal(at(20, 0, 0)) {
		t.Errorf("the end date is a change: %v %v", got, ok)
	}
	// adjacent windows do not flip at their seam
	seam := []linkv1.Window{{Days: all, From: 600, To: 700}, {Days: all, From: 700, To: 800}}
	got, ok = NextChange(seam, 0, 0, at(12, 10, 30))
	if !ok || !got.Equal(at(12, 13, 20)) {
		t.Errorf("seam: %v %v", got, ok)
	}
}

func randomWindows(r *rand.Rand) []linkv1.Window {
	ws := make([]linkv1.Window, r.Intn(4))
	for i := range ws {
		ws[i] = linkv1.Window{Days: uint8(1 + r.Intn(127)), From: r.Intn(1440), To: r.Intn(1440)}
	}
	return ws
}

// Active never changes before NextChange and changes exactly at it.
func TestActiveFlipsExactlyAtNextChange(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	base := at(10, 0, 0)
	for i := 0; i < 300; i++ {
		ws := randomWindows(r)
		var startsAt, endsAt int64
		if r.Intn(3) == 0 {
			startsAt = ms(base.Add(time.Duration(r.Intn(5*24*60)) * time.Minute))
			endsAt = startsAt + int64(r.Intn(6*24*60))*60000 + 60000
		}
		now := base.Add(time.Duration(r.Intn(7*24*60)) * time.Minute).Add(time.Duration(r.Intn(60)) * time.Second)
		cur := Active(ws, startsAt, endsAt, now)
		next, ok := NextChange(ws, startsAt, endsAt, now)
		if !ok {
			for m := 0; m < 9*24*60; m += 37 {
				if Active(ws, startsAt, endsAt, now.Add(time.Duration(m)*time.Minute)) != cur {
					t.Fatalf("case %d %+v: no change reported but it changes", i, ws)
				}
			}
			continue
		}
		if !next.After(now) || Active(ws, startsAt, endsAt, next) == cur || Active(ws, startsAt, endsAt, next.Add(-time.Nanosecond)) != cur {
			t.Fatalf("case %d %+v: now %s next %s", i, ws, now, next)
		}
		for step := now; step.Before(next); step = step.Add(7*time.Minute + 13*time.Second) {
			if Active(ws, startsAt, endsAt, step) != cur {
				t.Fatalf("case %d %+v: changed at %s, before %s", i, ws, step, next)
			}
		}
	}
}

func TestWindowStartIsWhereTheRunningStretchBegan(t *testing.T) {
	day := []linkv1.Window{{Days: all, From: 8 * 60, To: 23 * 60}}
	night := []linkv1.Window{{Days: sat, From: 22 * 60, To: 2 * 60}}
	cases := []struct {
		name string
		ws   []linkv1.Window
		now  time.Time
		want time.Time
		ok   bool
	}{
		{"a normal window began this morning", day, at(12, 12, 0), at(12, 8, 0), true},
		{"exactly at the start", day, at(12, 8, 0), at(12, 8, 0), true},
		{"outside the window there is no start", day, at(12, 7, 0), time.Time{}, false},
		{"midnight crossing, before midnight", night, at(12, 23, 30), at(12, 22, 0), true},
		{"midnight crossing, after midnight belongs to yesterday", night, at(13, 1, 0), at(12, 22, 0), true},
		{"no windows: the day began at midnight", nil, at(12, 17, 45), at(12, 0, 0), true},
	}
	for _, c := range cases {
		got, ok := WindowStart(c.ws, c.now)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("%s: got %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}
