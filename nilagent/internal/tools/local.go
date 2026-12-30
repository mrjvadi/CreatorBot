package tools

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/calendar"
	"github.com/mrjvadi/nilagent/internal/prices"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/units"
)

func always(f func(settings.Features) bool) func(*Session) bool {
	return func(s *Session) bool { return f(s.who.Features) }
}

func localTools() []tool {
	return []tool{
		{define("convert", "Convert an amount between units ("+strings.Join(units.Names(), ", ")+") or between currencies at the free-market rate (toman, rial, "+
			strings.Join(prices.IDs(), ", ")+").",
			`{"type":"object","properties":{"amount":{"type":"number"},"from":{"type":"string"},"to":{"type":"string"}},"required":["amount","from","to"]}`),
			always(func(f settings.Features) bool { return f.Convert }),
			(*Session).convert},
		{define("calendar", "Convert jalali/gregorian/islamic dates and give holidays; no date is today; days lists a span.",
			`{"type":"object","properties":{"calendar":{"type":"string","enum":["jalali","gregorian","islamic"]},"year":{"type":"integer"},"month":{"type":"integer"},"day":{"type":"integer"},"days":{"type":"integer"}}}`),
			always(func(f settings.Features) bool { return f.Calendar }),
			(*Session).calendarTool},
		{define("world_time", "The time now in a time zone, given as an IANA name such as Europe/London.",
			`{"type":"object","properties":{"zone":{"type":"string"}},"required":["zone"]}`),
			always(func(f settings.Features) bool { return f.WorldTime }),
			(*Session).worldTime},
		{define("random", "Dice, coin, choose one of items, or split into teams. Never make up a result.",
			`{"type":"object","properties":{"kind":{"type":"string","enum":["dice","coin","choose","teams"]},"sides":{"type":"integer"},"count":{"type":"integer"},"items":{"type":"array","items":{"type":"string"}}},"required":["kind"]}`),
			always(func(f settings.Features) bool { return f.Random }),
			(*Session).random},
		{define("poll", "Open a poll in this group, only when a member asked for one.",
			`{"type":"object","properties":{"text":{"type":"string","description":"the question"},"items":{"type":"array","items":{"type":"string"},"description":"2 to 10 options"}},"required":["text","items"]}`),
			func(s *Session) bool { return !s.who.Private && s.who.Features.Poll },
			(*Session).makePoll},
	}
}

// toman is what one of a currency is worth.
func (s *Session) toman(ctx context.Context, name string) (float64, error) {
	switch name {
	case "toman":
		return 1, nil
	case "rial":
		return 0.1, nil
	}
	asset, ok := prices.Find(name)
	switch {
	case !ok:
		return 0, errText("unknown unit or currency " + clip(name, 30))
	case !s.who.Features.MarketPrice || s.box.Prices == nil:
		return 0, errText("prices are not connected, so currencies cannot be converted")
	}
	p, err := s.box.Prices.Toman(ctx, asset.Symbol)
	if err != nil {
		return 0, errText("the price source is not answering; do not guess a rate")
	}
	return p.Value, nil
}

func (s *Session) convert(ctx context.Context, a args) (string, error) {
	from, to := strings.ToLower(strings.TrimSpace(a.From)), strings.ToLower(strings.TrimSpace(a.To))
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	if v, ok := units.Convert(a.Amount, from, to); ok {
		return fmt.Sprintf("%s %s = %s %s", number(a.Amount), from, strconv.FormatFloat(v, 'g', 8, 64), to), nil
	}
	in, err := s.toman(ctx, from)
	if err != nil {
		return "", err
	}
	out, err := s.toman(ctx, to)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %s = %s %s (free-market rate now, source: baseProg market data)",
		number(a.Amount), from, money(a.Amount*in/out), to), nil
}

func money(v float64) string {
	if v >= 1000 {
		return prices.Grouped(v)
	}
	return strconv.FormatFloat(v, 'g', 6, 64)
}

func dayLine(d calendar.Day) string {
	ymd := func(x calendar.Date) string { return fmt.Sprintf("%04d-%02d-%02d", x.Year, x.Month, x.Day) }
	line := fmt.Sprintf("%s | jalali %s | gregorian %s | islamic %s", d.Weekday, ymd(d.Jalali), ymd(d.Gregorian), ymd(d.Islamic))
	for _, h := range d.Holidays {
		line += " | holiday: " + h.Name
		if h.Lunar {
			line += " (lunar: may differ by a day)"
		}
	}
	return line
}

const calendarNote = "\nIslamic dates are calculated; Iran's official ones follow the moon and may differ by a day. Holiday table: "

func (s *Session) calendarTool(_ context.Context, a args) (string, error) {
	now := s.box.Now().In(s.box.Zone)
	today := calendar.Date{Year: now.Year(), Month: int(now.Month()), Day: now.Day()}
	if a.Days > 0 {
		var b strings.Builder
		for _, d := range calendar.Between(today, min(a.Days, 370)) {
			b.WriteString(dayLine(d) + "\n")
		}
		if b.Len() == 0 {
			b.WriteString("no holidays in that time\n")
		}
		return b.String() + calendarNote + calendar.Source(), nil
	}
	name, date := a.Calendar, calendar.Date{Year: a.Year, Month: a.Month, Day: a.Day}
	if a.Year == 0 {
		name, date = calendar.Gregorian, today
	}
	d, ok := calendar.Of(name, date)
	if !ok {
		return "", errText("that is not a date of that calendar")
	}
	return dayLine(d) + calendarNote + calendar.Source(), nil
}

func (s *Session) worldTime(_ context.Context, a args) (string, error) {
	zone, err := time.LoadLocation(strings.TrimSpace(a.Zone))
	if err != nil || a.Zone == "" || a.Zone == "Local" {
		return "", errText("unknown time zone; use an IANA name like Asia/Tokyo")
	}
	return s.box.Now().In(zone).Format("Monday 2006-01-02 15:04 (UTC-07:00)"), nil
}

// roll is a fair number from 0 to n-1.
func roll(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0 // the system's source does not fail
	}
	return int(v.Int64())
}

func shuffled(in []string) []string {
	out := slices.Clone(in)
	for i := len(out) - 1; i > 0; i-- {
		j := roll(i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (s *Session) random(_ context.Context, a args) (string, error) {
	count := min(max(a.Count, 1), 20)
	switch a.Kind {
	case "dice":
		sides := a.Sides
		if sides == 0 {
			sides = 6
		}
		if sides < 2 || sides > 1000 {
			return "", errText("sides must be 2 to 1000")
		}
		out := make([]string, count)
		for i := range out {
			out[i] = strconv.Itoa(1 + roll(sides))
		}
		return "rolled: " + strings.Join(out, ", "), nil
	case "coin":
		out := make([]string, count)
		for i := range out {
			out[i] = []string{"heads", "tails"}[roll(2)]
		}
		return "tossed: " + strings.Join(out, ", "), nil
	}
	return pickFrom(a.Kind, a.Items, a.Count)
}

func pickFrom(kind string, items []string, teams int) (string, error) {
	if len(items) < 2 || len(items) > 100 {
		return "", errText("give 2 to 100 items")
	}
	switch kind {
	case "choose":
		return "chosen: " + clip(items[roll(len(items))], 200), nil
	case "teams":
		n := min(max(teams, 2), len(items))
		out := make([][]string, n)
		for i, name := range shuffled(items) {
			out[i%n] = append(out[i%n], clip(name, 60))
		}
		var b strings.Builder
		for i, team := range out {
			fmt.Fprintf(&b, "team %d: %s\n", i+1, strings.Join(team, ", "))
		}
		return b.String(), nil
	}
	return "", errText("kind must be dice, coin, choose or teams")
}

func (s *Session) makePoll(_ context.Context, a args) (string, error) {
	// What others wrote may be in the prompt, so the member's own words must
	// ask for it.
	if !speaksOf(s.who.Own, "poll") {
		return "", errText("a poll is opened only when a member asks for one")
	}
	q := strings.TrimSpace(a.Text)
	if q == "" || utf8.RuneCountInString(q) > 300 || len(a.Items) < 2 || len(a.Items) > 10 {
		return "", errText("a poll needs a question of at most 300 characters and 2 to 10 options")
	}
	options := make([]string, len(a.Items))
	for i, o := range a.Items {
		if options[i] = strings.TrimSpace(o); options[i] == "" || utf8.RuneCountInString(options[i]) > 100 {
			return "", errText("an option has 1 to 100 characters")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.poll = &Poll{Question: q, Options: options}
	return "the poll will be opened under your answer; say it in a few words", nil
}
