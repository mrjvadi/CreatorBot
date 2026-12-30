// Package card is the card number of a card-to-card method: how it is typed,
// checked and shown where the full number must not be.
package card

import (
	"errors"
	"strings"
)

// ErrInvalid is a number that is not a card's.
var ErrInvalid = errors.New("card: not a valid card number")

// Length is the digits of an Iranian bank card.
const Length = 16

// Parse reads what an owner typed: spaces and dashes are dropped, Persian and
// Arabic digits read as Latin ones, and the Luhn check must pass.
func Parse(typed string) (string, error) {
	var b strings.Builder
	for _, c := range typed {
		switch {
		case c >= '0' && c <= '9':
			b.WriteRune(c)
		case c >= '\u06f0' && c <= '\u06f9':
			b.WriteRune('0' + c - '\u06f0')
		case c >= '\u0660' && c <= '\u0669':
			b.WriteRune('0' + c - '\u0660')
		case c == ' ' || c == '-' || c == '\u200c':
		default:
			return "", ErrInvalid
		}
	}
	n := b.String()
	if len(n) != Length || !Luhn(n) {
		return "", ErrInvalid
	}
	return n, nil
}

// Luhn reports whether digits pass the Luhn check.
func Luhn(digits string) bool {
	if digits == "" {
		return false
	}
	sum, double := 0, false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i]) - '0'
		if d < 0 || d > 9 {
			return false
		}
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum, double = sum+d, !double
	}
	return sum%10 == 0
}

// Mask shows the first six and last four digits.
func Mask(n string) string {
	if len(n) < 10 {
		return strings.Repeat("*", len(n))
	}
	return n[:6] + strings.Repeat("*", len(n)-10) + n[len(n)-4:]
}
