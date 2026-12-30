package fa

import (
	"fmt"
	"time"
)

// Tehran is Iran's civil time. Iran abolished daylight saving in 2022, so a
// fixed +03:30 offset is right for every date the platform holds.
var Tehran = time.FixedZone("Asia/Tehran", 3*3600+1800)

var months = [...]string{"فروردین", "اردیبهشت", "خرداد", "تیر", "مرداد", "شهریور",
	"مهر", "آبان", "آذر", "دی", "بهمن", "اسفند"}

// Jalali converts a Gregorian date to Solar Hijri (Borkowski's algorithm, as
// in jalaali-js). m is 1-12.
func Jalali(gy, gm, gd int) (jy, jm, jd int) {
	gdm := [...]int{0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334}
	gy2 := gy
	if gm > 2 {
		gy2 = gy + 1
	}
	days := 355666 + 365*gy + (gy2+3)/4 - (gy2+99)/100 + (gy2+399)/400 + gd + gdm[gm-1]
	jy = -1595 + 33*(days/12053)
	days %= 12053
	jy += 4 * (days / 1461)
	days %= 1461
	if days > 365 {
		jy += (days - 1) / 365
		days = (days - 1) % 365
	}
	if days < 186 {
		jm = 1 + days/31
		jd = 1 + days%31
	} else {
		jm = 7 + (days-186)/30
		jd = 1 + (days-186)%30
	}
	return
}

func parts(t time.Time) (jy, jm, jd int, t2 time.Time) {
	t = t.In(Tehran)
	jy, jm, jd = Jalali(t.Year(), int(t.Month()), t.Day())
	return jy, jm, jd, t
}

// Date is "15 آبان 1405" in Tehran time.
func Date(t time.Time) string {
	jy, jm, jd, _ := parts(t)
	return fmt.Sprintf("%d %s %d", jd, months[jm-1], jy)
}

// DateTime is "15 آبان 1405، 14:30" in Tehran time.
func DateTime(t time.Time) string {
	_, _, _, t = parts(t)
	return Date(t) + fmt.Sprintf("، %02d:%02d", t.Hour(), t.Minute())
}

// ShortDateTime is "15 آبان، 14:30" (no year), for recent events.
func ShortDateTime(t time.Time) string {
	jy, jm, jd, t := parts(t)
	_ = jy
	return fmt.Sprintf("%d %s، %02d:%02d", jd, months[jm-1], t.Hour(), t.Minute())
}

// Relative describes t as seen from now: «همین حالا», «2 ساعت پیش»,
// «5 دقیقه دیگر», «دیروز», «فردا», «3 روز دیگر». Beyond 30 days it falls back
// to Date. Day granularity uses Tehran calendar days.
func Relative(t, now time.Time) string {
	d := t.Sub(now)
	abs := d
	if abs < 0 {
		abs = -abs
	}
	suffix := " دیگر"
	if d < 0 {
		suffix = " پیش"
	}
	switch {
	case abs < time.Minute:
		return "همین حالا"
	case abs < time.Hour:
		return fmt.Sprintf("%d دقیقه", int(abs/time.Minute)) + suffix
	case abs < 24*time.Hour:
		return fmt.Sprintf("%d ساعت", int(abs/time.Hour)) + suffix
	}
	days := dayNumber(t) - dayNumber(now)
	switch {
	case days == -1:
		return "دیروز"
	case days == 1:
		return "فردا"
	case days < -30 || days > 30:
		return Date(t)
	case days < 0:
		return fmt.Sprintf("%d روز پیش", -days)
	}
	return fmt.Sprintf("%d روز دیگر", days)
}

// dayNumber counts Tehran calendar days since the Unix epoch day.
func dayNumber(t time.Time) int {
	t = t.In(Tehran)
	return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// Duration is a coarse human length: «7 روز», «1 ماه» (30 days), «2 سال»
// (365 days), «3 ساعت», «5 دقیقه», «30 ثانیه». It truncates; negative is
// treated as its absolute value.
func Duration(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	const day = 24 * time.Hour
	var n int64
	var unit string
	switch {
	case d >= 365*day:
		n, unit = int64(d/(365*day)), "سال"
	case d >= 30*day:
		n, unit = int64(d/(30*day)), "ماه"
	case d >= day:
		n, unit = int64(d/day), "روز"
	case d >= time.Hour:
		n, unit = int64(d/time.Hour), "ساعت"
	case d >= time.Minute:
		n, unit = int64(d/time.Minute), "دقیقه"
	default:
		n, unit = int64(d/time.Second), "ثانیه"
	}
	return fmt.Sprintf("%d %s", n, unit)
}
