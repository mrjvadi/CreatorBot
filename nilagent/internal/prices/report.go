package prices

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/nilagent/internal/baseprog"
)

// Stale is how old a price may be before its age is pointed out.
const Stale = 15 * time.Minute

// spread is how far the tether price may be from the dollar's before the two are
// said to disagree.
const spread = 0.10

const officialNote = "These are free-market prices. The official, NIMA, 4200 and 28500 rates are not given by this source; " +
	"if the user asked for one by name, say so, and label any figure from elsewhere as an official rate."

// Report is the answer of the price tool: what the model reads, and the free
// dollar when it was fetched (0 when not).
func Report(ctx context.Context, src Source, ids []string, now time.Time, zone *time.Location) (text string, dollar float64) {
	if src == nil {
		return "Prices are not connected on this bot. Tell the user so. Do not guess a price and do not take one from the web.", 0
	}
	var b strings.Builder
	failed := false
	for _, id := range ids {
		a, ok := Find(id)
		if !ok {
			fmt.Fprintf(&b, "%s: no such item\n", id)
			continue
		}
		p, err := src.Toman(ctx, a.Symbol)
		if err != nil {
			failed = true
			fmt.Fprintf(&b, "%s: %s\n", a.Name, why(err))
			continue
		}
		if a.ID == "dollar" {
			dollar = p.Value
		}
		b.WriteString(line(a, p, now, zone))
		if a.ID == "dollar" {
			b.WriteString(cross(ctx, src, p.Value))
		}
	}
	if failed {
		b.WriteString("Where a price is missing, say the source did not answer. Never guess it.\n")
	}
	b.WriteString(officialNote)
	return b.String(), dollar
}

func why(err error) string {
	if errors.Is(err, baseprog.ErrUnit) {
		return "the source did not name the unit, so the price is not used"
	}
	return "the price source is not answering"
}

func line(a Asset, p baseprog.Price, now time.Time, zone *time.Location) string {
	when := "time unknown"
	if !p.At.IsZero() {
		when = p.At.In(zone).Format("2006-01-02 15:04") + " " + zone.String()
		switch old := now.Sub(p.At) > Stale; {
		case old && p.Sources > 1:
			when = fmt.Sprintf("time unknown (middle of %d sources, at least one of them old)", p.Sources)
		case old:
			when += " (older than 15 minutes: say the time)"
		}
	}
	return fmt.Sprintf("%s: %s toman, updated %s, source: baseProg market data\n", a.Name, Grouped(p.Value), when)
}

// cross compares the dollar with tether, its usual stand-in.
func cross(ctx context.Context, src Source, dollar float64) string {
	t, err := src.Toman(ctx, "tether")
	if err != nil {
		return ""
	}
	if far(t.Value, dollar, spread) {
		return fmt.Sprintf("Note: Tether trades at %s toman, far from this figure; say the two sources disagree.\n", Grouped(t.Value))
	}
	return fmt.Sprintf("Cross-check: Tether %s toman.\n", Grouped(t.Value))
}

func far(a, b, by float64) bool { return a > b*(1+by) || a < b*(1-by) }

// Grouped writes a whole number with thousands separators, in Latin digits.
func Grouped(v float64) string {
	s := strconv.FormatFloat(v, 'f', 0, 64)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
