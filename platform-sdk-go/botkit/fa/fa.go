// Package fa formats numbers, money, dates and statuses the way the platform's
// bot style guide (rules/22-bot-ux.md) wants them: Latin digits, "," as the
// thousands separator, "." as the decimal mark, Jalali dates in Tehran time.
// Bots never write Persian digits; an owner may type them in the texts page.
//
// Pure functions; no state.
package fa

import (
	"strconv"
	"strings"
)

// Int formats n with "," every three digits: 1,250.
func Int(n int64) string { return format(n, 0, true) }

// Amount formats a minor-unit amount: Amount(1250500, 3, "TON") is
// "1,250.5 TON". Trailing zeros after the decimal mark are dropped; asset may
// be empty (no suffix). decimals < 0 is treated as 0.
func Amount(minor int64, decimals int, asset string) string {
	s := format(minor, decimals, true)
	if asset != "" {
		s += " " + asset
	}
	return s
}

// AmountCode is the form to copy, for use inside <code>: "1250.5". No
// thousands separator, trailing zeros dropped, no asset.
func AmountCode(minor int64, decimals int) string { return format(minor, decimals, false) }

func format(minor int64, decimals int, group bool) string {
	if decimals < 0 {
		decimals = 0
	}
	neg := minor < 0
	// uint64 negation is safe for math.MinInt64.
	u := uint64(minor)
	if neg {
		u = -u
	}
	digits := strconv.FormatUint(u, 10)
	if len(digits) <= decimals {
		digits = strings.Repeat("0", decimals-len(digits)+1) + digits
	}
	ip, fp := digits[:len(digits)-decimals], digits[len(digits)-decimals:]
	fp = strings.TrimRight(fp, "0")
	if group {
		var b strings.Builder
		for i, r := range ip {
			if i > 0 && (len(ip)-i)%3 == 0 {
				b.WriteByte(',')
			}
			b.WriteRune(r)
		}
		ip = b.String()
	}
	out := ip
	if fp != "" {
		out += "." + fp
	}
	if neg && out != "0" {
		out = "-" + out
	}
	return out
}
