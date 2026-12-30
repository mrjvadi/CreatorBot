package lang

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

// V are the named values of a message. An integer is written as the language
// writes numbers, a time.Duration as a length of time, a time.Time as a date;
// a string is placed as it is. The integer named "count" picks the plural form.
type V map[string]any

// Printer writes one language. The text is plain: a caller sending HTML escapes
// the values it did not write (owner-editable texts go through kit/bottext).
type Printer struct {
	Lang Lang
	b    *Bundle
}

// Printer of code; an unknown code prints Persian.
func (b *Bundle) Printer(code string) Printer {
	l, ok := b.langs[code]
	if !ok {
		l = b.langs[Default]
	}
	return Printer{Lang: l, b: b}
}

// T is the message of key with its values filled in one pass, so a value is
// never read as a placeholder. A key no language has is a programmer's mistake:
// it is logged and shows as "…", never as the key or as nothing.
func (p Printer) T(key string, values ...V) string {
	var v V
	if len(values) > 0 {
		v = values[0]
	}
	m, ok := p.b.find(p.Lang.Code, key)
	if !ok {
		p.b.log.Error("unknown message", "key", key)
		return "…"
	}
	text := m.text
	if m.forms != nil {
		text = p.form(m.forms, v["count"])
	}
	return placeholder.ReplaceAllStringFunc(text, func(s string) string {
		x, ok := v[s[1:len(s)-1]]
		if !ok {
			return s
		}
		return p.value(x)
	})
}

// formName is the catalogue's name of a CLDR plural form.
func formName(f plural.Form) string {
	switch f {
	case plural.Zero:
		return "zero"
	case plural.One:
		return "one"
	case plural.Two:
		return "two"
	case plural.Few:
		return "few"
	case plural.Many:
		return "many"
	}
	return "other"
}

// form picks by the CLDR rule of the language.
func (p Printer) form(forms map[string]string, count any) string {
	n, ok := integer(count)
	if ok {
		if n < 0 {
			n = -n
		}
		tag := language.Make(p.Lang.Locale)
		f := plural.Cardinal.MatchPlural(tag, int(n%10_000_000), 0, 0, 0, 0)
		if text, ok := forms[formName(f)]; ok {
			return text
		}
	}
	return forms["other"]
}

func integer(x any) (int64, bool) {
	switch n := x.(type) {
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint32:
		return int64(n), true
	case uint:
		return unsigned(uint64(n))
	case uint64:
		return unsigned(n)
	}
	return 0, false
}

// unsigned is n when it fits; a larger one is written as it is.
func unsigned(n uint64) (int64, bool) {
	if n > math.MaxInt64 {
		return 0, false
	}
	return int64(n), true
}

func (p Printer) value(x any) string {
	if n, ok := integer(x); ok {
		return p.Int(n)
	}
	switch v := x.(type) {
	case string:
		return v
	case time.Duration:
		return p.Duration(v)
	case time.Time:
		return p.Date(v)
	}
	return fmt.Sprint(x)
}

// Digits writes the Latin digits of s in the language's digits.
func (p Printer) Digits(s string) string {
	if p.Lang.Digits == "" {
		return s
	}
	digits := []rune(p.Lang.Digits)
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return digits[r-'0']
		}
		return r
	}, s)
}

// Int is n with thousands separated: 1,250 or 1,250.
func (p Printer) Int(n int64) string { return p.Amount(n, 0, "") }

// Amount writes a minor-unit amount, trailing zeros dropped, the asset after it
// when not empty: Amount(1250500, 3, "TON").
func (p Printer) Amount(minor int64, decimals int, asset string) string {
	latin := fa.AmountCode(minor, decimals)
	sign := ""
	if strings.HasPrefix(latin, "-") {
		sign, latin = "-", latin[1:]
	}
	whole, fraction, _ := strings.Cut(latin, ".")
	var out strings.Builder
	out.WriteString(sign)
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			out.WriteString(p.Lang.Group)
		}
		out.WriteRune(r)
	}
	if fraction != "" {
		out.WriteString(p.Lang.Decimal + fraction)
	}
	if asset != "" {
		out.WriteString(" " + asset)
	}
	return p.Digits(out.String())
}

// dateValues are the parts of t in Tehran time and the language's calendar.
func (p Printer) dateValues(t time.Time) V {
	t = t.In(fa.Tehran)
	year, month, day := t.Year(), int(t.Month()), t.Day()
	if p.Lang.Calendar == Persian {
		year, month, day = fa.Jalali(year, month, day)
	}
	cal := p.Lang.Calendar
	if cal != Persian {
		cal = Gregorian
	}
	return V{"day": p.Digits(strconv.Itoa(day)), "year": p.Digits(strconv.Itoa(year)),
		"month": p.T("month." + cal + "." + strconv.Itoa(month)),
		"time":  p.Time(t)}
}

// Time is the clock in Tehran: 14:30.
func (p Printer) Time(t time.Time) string { return p.Digits(t.In(fa.Tehran).Format("15:04")) }

// Date is "15 آبان 1405" or "November 6, 2026".
func (p Printer) Date(t time.Time) string { return p.T("date.day", p.dateValues(t)) }

// DateTime is the date and the time.
func (p Printer) DateTime(t time.Time) string {
	v := p.dateValues(t)
	v["date"] = p.Date(t)
	return p.T("date.time", v)
}

// ShortDateTime leaves the year out, for recent events.
func (p Printer) ShortDateTime(t time.Time) string { return p.T("date.short", p.dateValues(t)) }

// Duration is a coarse length: its largest whole unit, as kit's Persian bots
// have always written it.
func (p Printer) Duration(d time.Duration) string {
	const day = 24 * time.Hour
	d = d.Abs()
	key, size := "duration.second", time.Second
	switch {
	case d >= 365*day:
		key, size = "duration.year", 365*day
	case d >= 30*day:
		key, size = "duration.month", 30*day
	case d >= day:
		key, size = "duration.day", day
	case d >= time.Hour:
		key, size = "duration.hour", time.Hour
	case d >= time.Minute:
		key, size = "duration.minute", time.Minute
	}
	return p.T(key, V{"count": int64(d / size)})
}

// Relative is t as seen from now: "2 ساعت پیش", "tomorrow", and the date beyond
// thirty days.
func (p Printer) Relative(t, now time.Time) string {
	d := t.Sub(now)
	key := "relative.future"
	if d < 0 {
		key = "relative.past"
	}
	switch {
	case d.Abs() < time.Minute:
		return p.T("relative.now")
	case d.Abs() < 24*time.Hour:
		return p.T(key, V{"duration": p.Duration(d)})
	}
	switch days := dayNumber(t) - dayNumber(now); {
	case days == -1:
		return p.T("relative.yesterday")
	case days == 1:
		return p.T("relative.tomorrow")
	case days < -30 || days > 30:
		return p.Date(t)
	case days < 0:
		return p.T(key, V{"duration": p.T("duration.day", V{"count": -days})})
	default:
		return p.T(key, V{"duration": p.T("duration.day", V{"count": days})})
	}
}

// dayNumber counts Tehran calendar days.
func dayNumber(t time.Time) int {
	t = t.In(fa.Tehran)
	return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}
