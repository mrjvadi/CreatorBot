// Package lang is every word the creator says to a customer in Telegram: the
// creator bot's screens and creatord's notices, one catalogue per language
// (fa.json), laid over the kit's. No Persian text stays in Go code.
package lang

import (
	"embed"
	"regexp"
	"strings"

	kitlang "github.com/mrjvadi/products/kit/lang"
)

//go:embed *.json
var files embed.FS

var words = kitlang.Embedded(files) //nolint:gochecknoglobals // the embedded files never change

// V are the named values of a message.
type V = kitlang.V

// T is the message of key, in Persian, with its values filled in. An integer is
// written with its thousands separated; a string is placed as it is. The text is plain
// unless the catalogue itself has markup: botkit/page escapes it.
func T(key string, values ...V) string {
	return words.Bundle().Printer(kitlang.Default).T(key, values...)
}

// Find is T for a key that may not exist.
func Find(key string) (string, bool) { return words.Bundle().Find(kitlang.Default, key) }

var (
	rePersian = regexp.MustCompile(`\p{Arabic}`)
	reDays    = regexp.MustCompile(`^(\d+) days?$`)
	// Plans are titled in the panel, often in Persian digits; the bot writes none.
	latinDigits = strings.NewReplacer("۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4",
		"۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9")
)

// ProductName is a product's Persian name when the catalogue still titles it in
// English; a Persian title is the operator's own and stays. slug may be empty
// (a notice knows only the title).
func ProductName(slug, title string) string {
	if rePersian.MatchString(title) {
		return title
	}
	for _, key := range []string{slug, strings.ToLower(strings.TrimSpace(title))} {
		if name, ok := Find("product." + key); ok && key != "" {
			return name
		}
	}
	return title
}

// PlanName is a plan's title without the product's, which stands beside it:
// «ربات محافظ 30 روزه» is «30 روزه», and «Uploader 30 days» too.
func PlanName(productTitle, planTitle string) string {
	planTitle = latinDigits.Replace(planTitle)
	t := strings.TrimSpace(strings.TrimPrefix(planTitle, latinDigits.Replace(productTitle)))
	if m := reDays.FindStringSubmatch(t); m != nil {
		return T("plan.days", V{"n": words.Bundle().Printer(kitlang.Default).Digits(m[1])})
	}
	if t == "" {
		return planTitle
	}
	return t
}
