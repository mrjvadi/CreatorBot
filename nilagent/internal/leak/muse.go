package leak

import (
	"regexp"
	"unicode/utf8"
)

var sensitiveMuse = regexp.MustCompile(`(?i)(https?://|www\.|@|[\p{N}][\p{N} +().-]{5,}|[a-z0-9_=-]{24,}|password|bearer|api[ _-]?key|token|secret|رمز|گذرواژه|توکن|کد ورود|شماره کارت|کد ملی)`)

func (f *Filter) MuseText(s string) string {
	if f.Leaks(s) || sensitiveMuse.MatchString(s) {
		return "«محتوای حساس پنهان شد»"
	}
	if utf8.RuneCountInString(s) > 1000 {
		return string([]rune(s)[:1000]) + "…"
	}
	return s
}
