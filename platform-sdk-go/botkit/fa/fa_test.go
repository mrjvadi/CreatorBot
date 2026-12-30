package fa

import (
	"testing"
	"time"
)

func eq(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestDigitsAmount(t *testing.T) {
	eq(t, "a 0123456789 b", "a 0123456789 b")
	eq(t, Amount(1250500, 3, "TON"), "1,250.5 TON")
	eq(t, Amount(5000000000, 9, "TON"), "5 TON")
	eq(t, Amount(500, 9, "TON"), "0.0000005 TON")
	eq(t, Amount(0, 9, "TON"), "0 TON")
	eq(t, Amount(1234567, 0, ""), "1,234,567")
	eq(t, Amount(-2500, 3, "TON"), "-2.5 TON")
	eq(t, Amount(999, 0, ""), "999")
	eq(t, Amount(1000, 0, ""), "1,000")
	eq(t, AmountCode(1250500, 3), "1250.5")
	eq(t, AmountCode(5000000000, 9), "5")
	eq(t, AmountCode(1, 9), "0.000000001")
	eq(t, Int(1234567), "1,234,567")
}

func tt(y int, m time.Month, d, h, mi int) time.Time {
	return time.Date(y, m, d, h, mi, 0, 0, Tehran)
}

func TestJalali(t *testing.T) {
	cases := []struct{ gy, gm, gd, jy, jm, jd int }{
		{2026, 11, 6, 1405, 8, 15},
		{2026, 3, 21, 1405, 1, 1},   // Nowruz 1405
		{2026, 3, 20, 1404, 12, 29}, // eve of Nowruz 1405 (1404 is common)
		{2025, 3, 20, 1403, 12, 30}, // leap Esfand 30
		{2025, 3, 21, 1404, 1, 1},
		{2021, 3, 20, 1399, 12, 30}, // leap
		{2021, 3, 21, 1400, 1, 1},
		{2024, 3, 20, 1403, 1, 1},
		{2000, 1, 1, 1378, 10, 11},
		{1979, 2, 11, 1357, 11, 22},
		{2026, 9, 23, 1405, 7, 1}, // 1 Mehr
	}
	for _, c := range cases {
		jy, jm, jd := Jalali(c.gy, c.gm, c.gd)
		if jy != c.jy || jm != c.jm || jd != c.jd {
			t.Errorf("%d-%d-%d: got %d/%d/%d want %d/%d/%d", c.gy, c.gm, c.gd, jy, jm, jd, c.jy, c.jm, c.jd)
		}
	}
}

func TestDates(t *testing.T) {
	d := tt(2026, 11, 6, 14, 30)
	eq(t, Date(d), "15 آبان 1405")
	eq(t, DateTime(d), "15 آبان 1405، 14:30")
	eq(t, ShortDateTime(d), "15 آبان، 14:30")
	// UTC input is shown in Tehran time: 21:00 UTC is 00:30 next day.
	eq(t, Date(time.Date(2026, 11, 6, 21, 0, 0, 0, time.UTC)), "16 آبان 1405")
	eq(t, Date(tt(2025, 3, 20, 10, 0)), "30 اسفند 1403")
	eq(t, Date(tt(2026, 3, 21, 0, 5)), "1 فروردین 1405")
}

func TestRelative(t *testing.T) {
	now := tt(2026, 11, 6, 12, 0)
	eq(t, Relative(now.Add(20*time.Second), now), "همین حالا")
	eq(t, Relative(now.Add(-2*time.Hour), now), "2 ساعت پیش")
	eq(t, Relative(now.Add(-5*time.Minute), now), "5 دقیقه پیش")
	eq(t, Relative(now.Add(3*time.Hour), now), "3 ساعت دیگر")
	eq(t, Relative(now.Add(-26*time.Hour), now), "دیروز")
	eq(t, Relative(now.Add(26*time.Hour), now), "فردا")
	eq(t, Relative(now.Add(3*24*time.Hour), now), "3 روز دیگر")
	eq(t, Relative(now.Add(-4*24*time.Hour), now), "4 روز پیش")
	eq(t, Relative(now.Add(-90*24*time.Hour), now), Date(now.Add(-90*24*time.Hour)))
}

func TestDuration(t *testing.T) {
	const day = 24 * time.Hour
	eq(t, Duration(7*day), "7 روز")
	eq(t, Duration(30*day), "1 ماه")
	eq(t, Duration(90*day), "3 ماه")
	eq(t, Duration(365*day), "1 سال")
	eq(t, Duration(168*time.Hour), "7 روز")
	eq(t, Duration(5*time.Hour), "5 ساعت")
	eq(t, Duration(90*time.Second), "1 دقیقه")
	eq(t, Duration(0), "0 ثانیه")
}

func TestStatus(t *testing.T) {
	eq(t, Active("فعال"), "🟢 فعال")
	eq(t, Pending("در انتظار"), "🟡 در انتظار")
	eq(t, Grace("در مهلت"), "🟠 در مهلت")
	eq(t, Stopped("متوقف"), "🔴 متوقف")
	eq(t, Cancelled("لغو شد"), "⚪️ لغو شد")
}
