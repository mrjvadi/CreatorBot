package botui

import (
	"errors"
	"strings"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
)

// Every asset on the platform has nine decimals (WL-02). Amounts are integers
// in minor units; a person's text is turned into one without a float, and one
// formatter turns it back.
const decimals = 9

// Why an amount was refused, so the bot can say what to fix.
var (
	ErrAmountSyntax    = errors.New("botui: not a number")
	ErrAmountSeparator = errors.New("botui: ambiguous separator")
)

// Format renders minor units for the user: "," between thousands,
// trailing zeros dropped ("12.5 TON"); the one formatter for every amount.
func Format(minor int64, asset string) string { return fa.Amount(minor, decimals, asset) }

// ParseAmount reads what a person typed as a positive amount of asset.
// Persian and Arabic digits are accepted, and "٫" as well as "." as the
// point. A comma, a slash or a thousands mark is refused, not guessed (is
// "1,500" one and a half or fifteen hundred?), as are signs, exponents and
// more than nine decimals. Zero and negative are refused.
func ParseAmount(text, asset string) (int64, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(text) {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= '۰' && r <= '۹':
			b.WriteRune('0' + (r - '۰'))
		case r >= '٠' && r <= '٩':
			b.WriteRune('0' + (r - '٠'))
		case r == '.' || r == '٫':
			b.WriteRune('.')
		case r == ',' || r == '،' || r == '٬' || r == '/':
			return 0, ErrAmountSeparator
		case r == ' ' || r == '‌' || r == '‎' || r == '‏':
			// invisible or spacing characters a phone keyboard adds
		default:
			return 0, ErrAmountSyntax
		}
	}
	a := moneyv1.Asset(asset)
	reg := moneyv1.RegistryFromSpecs(map[moneyv1.Asset]moneyv1.Spec{a: {Asset: a, Decimals: decimals, Symbol: asset, Enabled: true}})
	p, err := moneyv1.ParsePositive(reg, a, b.String())
	if err != nil {
		return 0, ErrAmountSyntax
	}
	return p.Minor(), nil
}
