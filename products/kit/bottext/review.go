package bottext

import (
	"cmp"
	"slices"
	"strings"

	"github.com/mrjvadi/products/kit/copycheck"
	"github.com/mrjvadi/products/kit/lang"
)

// Review is a product's copy test (rules/22-bot-ux.md §11.9): its catalogues
// and its declared texts and keyboards, in every language. exceptions is the
// product's copy-exceptions.txt. An empty result passes.
func Review(reg Registry, cat *lang.Bundle, exceptions string) []copycheck.Finding {
	base := localize(reg, cat, lang.Default)
	found := cat.Review()
	for _, l := range cat.Languages() {
		r := base
		if l.Code != lang.Default {
			r = localize(base, cat, l.Code)
		}
		found = append(found, review(l.Code, r)...)
	}
	// A text from a catalogue is found by both passes.
	seen := map[copycheck.Finding]bool{}
	found = slices.DeleteFunc(found, func(f copycheck.Finding) bool {
		f.Key = strings.TrimPrefix(strings.TrimPrefix(f.Key, "text."), "button.")
		dup := seen[f]
		seen[f] = true
		return dup
	})
	slices.SortStableFunc(found, func(a, b copycheck.Finding) int { return cmp.Compare(a.Lang+a.Key, b.Lang+b.Key) })
	return copycheck.Except(found, copycheck.ParseExceptions(exceptions))
}

func review(code string, r Registry) []copycheck.Finding {
	var out []copycheck.Finding
	var labels []string
	for _, s := range r.Screens {
		for _, row := range s.Rows {
			for _, b := range row {
				if !b.Data {
					labels = append(labels, b.Default)
				}
			}
		}
	}
	for _, t := range r.Texts {
		out = append(out, copycheck.Text(code, t.Key, t.Default)...)
		out = append(out, copycheck.Quotes(code, t.Key, t.Default, labels)...)
	}
	for _, s := range r.Screens {
		screen := copycheck.Screen{ID: s.ID, Confirm: s.Confirm, Reply: s.Reply, Start: s.ID == r.Start}
		for _, row := range s.Rows {
			var kept []copycheck.Button
			for _, b := range row {
				if !b.Data {
					kept = append(kept, copycheck.Button{Key: b.Key, Label: b.Default, Style: b.Style,
						Back: b.To == BackScreen || b.To == r.Start})
				}
			}
			screen.Rows = append(screen.Rows, kept)
		}
		out = append(out, copycheck.Keyboard(code, screen)...)
	}
	return out
}
