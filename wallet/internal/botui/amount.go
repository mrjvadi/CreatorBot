package botui

import (
	"errors"
	"strings"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
)

// registry is the asset table used for decimals. Only decimals are read from
// it; which assets exist is decided by the wallet, not by this bot.
var registry = moneyv1.NewRegistry()

// ErrBadAmount is any input that is not a usable positive TON amount.
var ErrBadAmount = errors.New("botui: not a valid amount")

// normalizeDigits maps Persian and Arabic-Indic digits to ASCII and the Arabic
// decimal separator to ".". Nothing else is changed, so anything odd is still
// rejected by the parser that follows.
func normalizeDigits(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= '۰' && r <= '۹': // Persian
			b.WriteRune('0' + (r - '۰'))
		case r >= '٠' && r <= '٩': // Arabic-Indic
			b.WriteRune('0' + (r - '٠'))
		case r == '٫': // Arabic decimal separator
			b.WriteByte('.')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ParseTON reads what a person typed as an amount of TON. No floats: the text
// is turned into nanoton digit by digit. A sign, an exponent, a thousands
// separator, more than nine decimals, zero and overflow are all refused.
func ParseTON(s string) (moneyv1.Positive, error) {
	s = normalizeDigits(s)
	if s == "" || len(s) > 24 {
		return moneyv1.Positive{}, ErrBadAmount
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	if !allDigits(whole) || (hasFrac && !allDigits(frac)) {
		return moneyv1.Positive{}, ErrBadAmount
	}
	p, err := moneyv1.ParsePositive(registry, moneyv1.AssetTON, s)
	if err != nil {
		return moneyv1.Positive{}, ErrBadAmount
	}
	return p, nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ParseUserID reads a numeric Telegram id typed by the user.
func ParseUserID(s string) (int64, bool) {
	s = normalizeDigits(s)
	if !allDigits(s) || len(s) > 15 {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		n = n*10 + int64(s[i]-'0')
	}
	return n, n > 0
}

// assetLabel is how an asset is named to the user.
func assetLabel(a moneyv1.Asset) string {
	switch a {
	case moneyv1.AssetTON:
		return "TON"
	case moneyv1.AssetCredit:
		return "اعتبار داخلی"
	}
	return string(a)
}

// decimalsOf is how many minor-unit digits an asset has.
func decimalsOf(asset moneyv1.Asset) int {
	if spec, err := registry.Spec(asset); err == nil {
		return int(spec.Decimals)
	}
	return 9
}

// FormatAmount is the one formatter for money shown to a person in prose:
// «1.5 TON», «2 اعتبار».
func FormatAmount(a moneyv1.Amount) string {
	return fa.Amount(a.Minor(), decimalsOf(a.Asset()), assetLabel(a.Asset()))
}

// FormatTON formats raw nanoton the same way.
func FormatTON(minor int64) string {
	return FormatAmount(moneyv1.MustNew(moneyv1.AssetTON, minor))
}

// codeNumber is the exact Latin number for a <code> span ("2.5"): what the
// person copies and types into their wallet.
func codeNumber(a moneyv1.Amount) string {
	return fa.AmountCode(a.Minor(), decimalsOf(a.Asset()))
}
