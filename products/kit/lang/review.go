package lang

import (
	"maps"
	"slices"
	"strings"

	"github.com/mrjvadi/products/kit/copycheck"
)

// formerSuffix is under which a button keeps the labels it had before, one per
// line, so an old keyboard is still recognised.
const formerSuffix = ".was"

// Former are the labels, in every language, that the message of key had before.
func (b *Bundle) Former(key string) []string {
	var out []string
	for _, all := range b.All(key + formerSuffix) {
		out = append(out, strings.Split(all, "\n")...)
	}
	return out
}

// Review is the copy check (rules/22-bot-ux.md §11.9) of every message of the
// catalogues. Sample values of the panel and former labels are not the bot's
// words. bottext.Review adds what a declaration knows.
func (b *Bundle) Review() []copycheck.Finding {
	var out []copycheck.Finding
	for _, l := range b.Languages() {
		for _, key := range slices.Sorted(maps.Keys(b.messages[l.Code])) {
			if !copycheck.Spoken(key) {
				continue
			}
			m := b.messages[l.Code][key]
			texts := []string{m.text}
			if m.forms != nil {
				texts = slices.Collect(maps.Values(m.forms))
			}
			for _, t := range texts {
				out = append(out, copycheck.Text(l.Code, key, t)...)
			}
		}
	}
	return out
}
