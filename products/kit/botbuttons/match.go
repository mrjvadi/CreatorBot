package botbuttons

import (
	"strings"
	"unicode"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// bare is a label without the invisible marks that keep its direction.
func bare(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) && r != 0x200c && r != 0x200d {
			return -1
		}
		return r
	}, s)
}

// filled reports whether built is the declared label, and what stands where
// each Value is.
func filled(declared, built string) (values []string, ok bool) {
	parts := strings.Split(bare(declared), Value)
	rest, ok := strings.CutPrefix(bare(built), parts[0])
	if !ok {
		return nil, false
	}
	for i, part := range parts[1:] {
		if i == len(parts)-2 { // the last literal ends the label
			value, ok := strings.CutSuffix(rest, part)
			return append(values, value), ok
		}
		value, after, ok := strings.Cut(rest, part)
		if !ok {
			return nil, false
		}
		values, rest = append(values, value), after
	}
	return nil, rest == ""
}

// identify is the declared button that built is on screen. label is the
// declared label of each key in the language the bot built it in. Callback data
// decides; a label tells apart buttons that lead to one place, and is all a
// link has.
func identify(screen Screen, built tg.InlineKeyboardButton, label func(Button) string) (found Button, values []string, ok bool) {
	var byData []Button
	for _, row := range screen.Rows {
		for _, b := range row {
			if b.List {
				continue
			}
			v, same := filled(label(b), built.Text)
			switch {
			case b.Data == "": // known by its label alone, link or press
				if same {
					return b, v, true
				}
			case b.matches(built.CallbackData):
				if same {
					return b, v, true
				}
				byData = append(byData, b)
			}
		}
	}
	if len(byData) == 1 {
		return byData[0], nil, true
	}
	return Button{}, nil, false
}

// compose puts the built button's values into an operator's label: where they
// wrote Value, in order, and the rest at the end.
func compose(label string, values []string) string {
	for _, v := range values {
		if strings.Contains(label, Value) {
			label = strings.Replace(label, Value, v, 1)
		} else if v != "" {
			label += " " + v
		}
	}
	return label
}
