package calendar

import (
	"testing"
	"time"
)

func TestKnownDaysConvertBetweenTheCalendars(t *testing.T) {
	cases := []struct{ g, j Date }{
		{Date{2026, 3, 21}, Date{1405, 1, 1}},
		{Date{2025, 3, 21}, Date{1404, 1, 1}},
		{Date{2024, 3, 20}, Date{1403, 1, 1}},
		{Date{2025, 3, 20}, Date{1403, 12, 30}},
		{Date{2026, 12, 25}, Date{1405, 10, 4}},
		{Date{1979, 2, 11}, Date{1357, 11, 22}},
	}
	for _, c := range cases {
		d, ok := Of(Gregorian, c.g)
		if !ok || d.Jalali != c.j {
			t.Errorf("%v: %v %v", c.g, d.Jalali, ok)
		}
		if back, ok := Of(Jalali, c.j); !ok || back.Gregorian != c.g {
			t.Errorf("%v: %v %v", c.j, back.Gregorian, ok)
		}
	}
}

func TestADayThatDoesNotExistIsRefused(t *testing.T) {
	for _, c := range []struct {
		cal string
		d   Date
	}{{Jalali, Date{1404, 12, 30}}, {Gregorian, Date{2026, 2, 29}}, {Gregorian, Date{2026, 13, 1}}, {"mayan", Date{1, 1, 1}}} {
		if _, ok := Of(c.cal, c.d); ok {
			t.Errorf("%s %v accepted", c.cal, c.d)
		}
	}
}

func TestNowruzIsAHolidayAndTheTableNamesItsSource(t *testing.T) {
	d, _ := Of(Jalali, Date{1405, 1, 1})
	if len(d.Holidays) == 0 || d.Holidays[0].Lunar || Source() == "" {
		t.Errorf("%+v", d.Holidays)
	}
	if d.Weekday != time.Saturday {
		t.Errorf("weekday %v", d.Weekday)
	}
}
