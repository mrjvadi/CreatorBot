package baseprog

import (
	"encoding/json"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

const (
	thousandsSep = "٬" // ٬
	decimalSep   = "٫" // ٫
)

var persianDigits = [...]rune{'۰', '۱', '۲', '۳', '۴', '۵', '۶', '۷', '۸', '۹'}

// PersianDigits swaps ASCII digits for Persian ones.
func PersianDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(persianDigits[r-'0'])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// FormatNumber renders v with Persian digits, «٬» between thousands and «٫»
// before the decimals. decimals < 0 chooses a sensible count from the size of
// the number; trailing zeros of an automatic choice are dropped.
func FormatNumber(v float64, decimals int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	auto := decimals < 0
	if auto {
		a := math.Abs(v)
		switch {
		case a >= 1000:
			decimals = 0
		case a >= 1:
			decimals = 2
		case a >= 0.01:
			decimals = 4
		default:
			decimals = 8
		}
	}
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	if auto && strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	intPart, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteString(thousandsSep)
		}
		b.WriteRune(r)
	}
	out := b.String()
	if frac != "" {
		out += decimalSep + frac
	}
	if neg && strings.Trim(out, "0٬٫") != "" {
		out = "-" + out
	}
	return PersianDigits(out)
}

var tagRE = regexp.MustCompile(`<[^>]{0,200}>`)

// CleanText makes an upstream string safe to put in a bot message: no tags,
// no control characters, collapsed blanks, at most max runes.
func CleanText(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	s = tagRE.ReplaceAllString(html.UnescapeString(tagRE.ReplaceAllString(s, "")), "")
	var b strings.Builder
	lastSpace, lastNL := false, false
	for _, r := range s {
		switch {
		case r == '\n':
			if !lastNL {
				b.WriteRune('\n')
			}
			lastSpace, lastNL = true, true
		case unicode.IsControl(r) || r == ' ' || r == ' ' || r == '‮' || r == '‭':
			// dropped; the bidi overrides could reorder the text around the value
		case unicode.IsSpace(r):
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
			}
		default:
			b.WriteRune(r)
			lastSpace, lastNL = false, false
		}
	}
	s = strings.TrimSpace(b.String())
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:max-1])) + "…"
	}
	return s
}

// A formatter turns an upstream JSON reply into the text of a key.
type formatter func(body []byte) (string, error)

func decodeObj(body []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func digPath(v any, path string) (any, bool) {
	if path == "" {
		return v, true
	}
	for _, part := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			next, ok := t[part]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(t) {
				return nil, false
			}
			v = t[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f, err == nil
	}
	return 0, false
}

// extract applies an operator key's path and format to a reply.
func extract(body []byte, path, format string) (string, error) {
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return "", err
	}
	v, ok := digPath(root, path)
	if !ok {
		return "", errNoValue
	}
	return renderValue(v, format)
}

func renderValue(v any, format string) (string, error) {
	switch format {
	case "number":
		f, ok := asFloat(v)
		if !ok {
			return "", errNoValue
		}
		return FormatNumber(f, -1), nil
	case "list":
		arr, ok := v.([]any)
		if !ok {
			return "", errNoValue
		}
		lines := make([]string, 0, len(arr))
		for _, it := range arr {
			if s := scalarText(it); s != "" {
				lines = append(lines, "• "+s)
			}
		}
		if len(lines) == 0 {
			return "", errNoValue
		}
		return CleanText(strings.Join(lines, "\n"), panelv1.MaxValueRunes), nil
	default:
		s := scalarText(v)
		if s == "" {
			return "", errNoValue
		}
		return CleanText(s, panelv1.MaxValueRunes), nil
	}
}

func scalarText(v any) string {
	switch t := v.(type) {
	case string:
		return CleanText(t, panelv1.MaxValueRunes)
	case float64:
		return FormatNumber(t, -1)
	case bool:
		if t {
			return "بله"
		}
		return "خیر"
	}
	return ""
}

type valueErr string

func (e valueErr) Error() string { return string(e) }

const errNoValue = valueErr("no value at that path")

// hasPersian reports whether s contains a Persian/Arabic-script letter.
func hasPersian(s string) bool {
	for _, r := range s {
		if r >= 0x0600 && r <= 0x06FF {
			return true
		}
	}
	return false
}
