package prices

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/mrjvadi/nilagent/internal/format"
)

const mark = " [official or old rate, not the free market price]"

var figureRE = regexp.MustCompile(`\d{1,3}(?:[,٬]\d{3})+|\d{4,}`)

// Mark notes every line that gives the dollar in toman or rial more than 30%
// away from the free market price, before the model reads it.
func Mark(text string, free float64) string {
	if free <= 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		plain := format.Latin(l)
		if !data().dollar.MatchString(plain) || !data().unit.MatchString(plain) {
			continue
		}
		scale := 1.0
		if data().rial.MatchString(plain) {
			scale = 10
		}
		for _, f := range figureRE.FindAllString(plain, -1) {
			n, err := strconv.ParseFloat(strings.NewReplacer(",", "", "٬", "").Replace(f), 64)
			if err == nil && far(n/scale, free, 0.30) {
				lines[i] = l + mark
				break
			}
		}
	}
	return strings.Join(lines, "\n")
}
