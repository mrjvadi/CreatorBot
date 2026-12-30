// Package calendar converts between the Jalali (Persian), Gregorian and Islamic
// calendars and knows Iran's public holidays. The Islamic dates are the
// arithmetical ones: Iran's official calendar follows the sighting of the moon
// and may differ by a day.
package calendar

import (
	_ "embed"
	"encoding/json"
	"sync"
	"time"
)

// Date is a day in one calendar.
type Date struct{ Year, Month, Day int }

// Holiday is a public holiday; Lunar ones may be a day off.
type Holiday struct {
	Name  string
	Lunar bool
}

//go:embed holidays.json
var holidaysFile []byte //nolint:gochecknoglobals // embedded, never written

type entry struct {
	M, D int
	Name string
}

type table struct {
	Source       string
	Solar, Lunar []entry
}

var holidays = sync.OnceValue(func() table { //nolint:gochecknoglobals // read once from the embedded file
	var t table
	_ = json.Unmarshal(holidaysFile, &t) // the embedded file is checked by a test
	return t
})

// Source is where the holiday table comes from.
func Source() string { return holidays().Source }

// The Julian day number is the step between the calendars.
func fromGregorian(y, m, d int) int {
	a := (14 - m) / 12
	y, m = y+4800-a, m+12*a-3
	return d + (153*m+2)/5 + 365*y + y/4 - y/100 + y/400 - 32045
}

func toGregorian(jdn int) Date {
	t := time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC).AddDate(0, 0, jdn-2451545)
	return Date{t.Year(), int(t.Month()), t.Day()}
}

// breaks are the years where the 33-year leap cycle of the Jalali calendar
// restarts (Borkowski's arithmetic, as in jalaali-js).
func breaks() []int {
	return []int{-61, 9, 38, 199, 426, 686, 756, 818, 1111, 1181, 1210, 1635, 2060, 2097, 2192, 2262, 2324, 2394, 2456, 3178}
}

// jalaliYear gives the March day (Gregorian) of 1 Farvardin of jy and the years
// since its last leap year (0 is a leap year).
func jalaliYear(jy int) (march, leap int) {
	list := breaks()
	gy, leapJ, jp, jump := jy+621, -14, list[0], 0
	for _, jm := range list[1:] {
		jump = jm - jp
		if jy < jm {
			break
		}
		leapJ += jump/33*8 + jump%33/4
		jp = jm
	}
	n := jy - jp
	leapJ += n/33*8 + (n%33+3)/4
	if jump%33 == 4 && jump-n == 4 {
		leapJ++
	}
	leapG := gy/4 - (gy/100+1)*3/4 - 150
	march = 20 + leapJ - leapG
	if jump-n < 6 {
		n = n - jump + (jump+4)/33*33
	}
	leap = ((n+1)%33 - 1) % 4
	if leap == -1 {
		leap = 4
	}
	return march, leap
}

func fromJalali(y, m, d int) int {
	march, _ := jalaliYear(y)
	return fromGregorian(y+621, 3, march) + (m-1)*31 - m/7*(m-7) + d - 1
}

func toJalali(jdn int) Date {
	y := toGregorian(jdn).Year - 621
	march, leap := jalaliYear(y)
	k := jdn - fromGregorian(y+621, 3, march)
	switch {
	case k >= 0 && k <= 185:
		return Date{y, 1 + k/31, k%31 + 1}
	case k >= 0:
		k -= 186
	default:
		y--
		k += 179
		if leap == 1 {
			k++
		}
	}
	return Date{y, 7 + k/30, k%30 + 1}
}

const islamicEpoch = 1948440

func fromIslamic(y, m, d int) int {
	return d + (59*(m-1)+1)/2 + (y-1)*354 + (3+11*y)/30 + islamicEpoch - 1
}

func toIslamic(jdn int) Date {
	y := (30*(jdn-islamicEpoch) + 10646) / 10631
	m := 1
	for m < 12 && jdn >= fromIslamic(y, m+1, 1) {
		m++
	}
	return Date{y, m, jdn - fromIslamic(y, m, 1) + 1}
}

// The calendars by name.
const (
	Gregorian = "gregorian"
	Jalali    = "jalali"
	Islamic   = "islamic"
)

// Day is one day in all three calendars.
type Day struct {
	Gregorian, Jalali, Islamic Date
	Weekday                    time.Weekday
	Holidays                   []Holiday
}

// Of converts a date of the named calendar; false when it is not a date.
func Of(calendar string, d Date) (Day, bool) {
	if d.Month < 1 || d.Month > 12 || d.Day < 1 || d.Day > 31 || d.Year < 1 || d.Year > 3000 {
		return Day{}, false
	}
	var jdn int
	var back func(int) Date
	switch calendar {
	case Gregorian:
		jdn, back = fromGregorian(d.Year, d.Month, d.Day), toGregorian
	case Jalali:
		jdn, back = fromJalali(d.Year, d.Month, d.Day), toJalali
	case Islamic:
		jdn, back = fromIslamic(d.Year, d.Month, d.Day), toIslamic
	default:
		return Day{}, false
	}
	// A day past the end of its month comes back as another day.
	if back(jdn) != d {
		return Day{}, false
	}
	return describe(jdn), true
}

func describe(jdn int) Day {
	g := toGregorian(jdn)
	out := Day{Gregorian: g, Jalali: toJalali(jdn), Islamic: toIslamic(jdn),
		Weekday: time.Date(g.Year, time.Month(g.Month), g.Day, 12, 0, 0, 0, time.UTC).Weekday()}
	t := holidays()
	for _, h := range t.Solar {
		if h.M == out.Jalali.Month && h.D == out.Jalali.Day {
			out.Holidays = append(out.Holidays, Holiday{Name: h.Name})
		}
	}
	// "The 30th of Safar" is the last day of the month, the 29th in a short one.
	last := out.Islamic.Day == 29 && toIslamic(jdn+1).Month != out.Islamic.Month
	for _, h := range t.Lunar {
		if h.M == out.Islamic.Month && (h.D == out.Islamic.Day || h.D == 30 && last) {
			out.Holidays = append(out.Holidays, Holiday{Name: h.Name, Lunar: true})
		}
	}
	if out.Weekday == time.Friday {
		out.Holidays = append(out.Holidays, Holiday{Name: "Friday (weekend)"})
	}
	return out
}

// Between are the holidays of the n days from the Gregorian date on, Fridays
// left out.
func Between(from Date, n int) []Day {
	start := fromGregorian(from.Year, from.Month, from.Day)
	var out []Day
	for i := range n {
		d := describe(start + i)
		if d.Weekday == time.Friday && len(d.Holidays) == 1 {
			continue
		}
		if len(d.Holidays) > 0 {
			out = append(out, d)
		}
	}
	return out
}
