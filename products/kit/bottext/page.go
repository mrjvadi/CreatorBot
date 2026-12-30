package bottext

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mrjvadi/products/kit/lang"
)

// page is the declaration as one language reads it.
type page struct {
	book    *Book
	code    string
	reg     Registry
	texts   map[string]Text
	screens map[string]Screen
	buttons map[string]Button
}

func newPage(b *Book, code string, reg Registry) *page {
	p := &page{book: b, code: code, reg: reg,
		texts: map[string]Text{}, screens: map[string]Screen{}, buttons: map[string]Button{}}
	for _, t := range reg.Texts {
		p.texts[t.Key] = t
	}
	for _, s := range reg.Screens {
		p.screens[s.ID] = s
		for _, row := range s.Rows {
			for _, btn := range row {
				if !btn.Data {
					p.buttons[btn.Key] = btn
				}
			}
		}
	}
	return p
}

func textMsg(t Text) string {
	if t.Msg != "" {
		return t.Msg
	}
	return "text." + t.Key
}

func buttonMsg(b Button) string {
	if b.Msg != "" {
		return b.Msg
	}
	return "button." + b.Key
}

// localize is reg in code. In Persian a declared word wins and an empty one is
// read from the catalogue; in another language the catalogue wins (with its
// fallback order) and the declared word is the last resort.
func localize(reg Registry, cat *lang.Bundle, code string) Registry {
	word := func(declared, key string) string {
		if code == lang.Default && declared != "" {
			return declared
		}
		if s, ok := cat.Find(code, key); ok {
			return s
		}
		return declared
	}
	variables := func(vars []Var) []Var {
		out := slices.Clone(vars)
		for i, v := range out {
			out[i].Label = word(v.Label, "var."+v.Name+".label")
			out[i].Sample = word(v.Sample, "var."+v.Name+".sample")
		}
		return out
	}
	out := Registry{Start: reg.Start, Globals: variables(reg.Globals),
		Texts: slices.Clone(reg.Texts), Screens: slices.Clone(reg.Screens)}
	for i, t := range out.Texts {
		msg := textMsg(t)
		t.Default = word(t.Default, msg)
		t.Title = word(t.Title, msg+".title")
		if t.GroupMsg != "" {
			t.Group = word(t.Group, t.GroupMsg)
		}
		t.When = word(t.When, msg+".when")
		t.Vars = variables(t.Vars)
		out.Texts[i] = t
	}
	for i, s := range out.Screens {
		rows := make([][]Button, len(s.Rows))
		for r, row := range s.Rows {
			rows[r] = slices.Clone(row)
			for j, btn := range rows[r] {
				rows[r][j].Default = word(btn.Default, buttonMsg(btn))
			}
		}
		out.Screens[i].Rows = rows
		if s.Target != "" {
			// A target declared as its own catalogue key has no words in Go.
			key, declared := "target."+s.ID, s.Target
			if declared == key {
				declared = ""
			}
			out.Screens[i].Target = cmp.Or(word(declared, key), s.Target)
		}
	}
	return withButtonVars(out, cat, code)
}

// in is the declaration in code, built when first asked for; an unknown code
// is Persian.
func (b *Book) in(code string) *page {
	if code == lang.Default || !b.cat.Has(code) {
		return b.home
	}
	if p, ok := b.pages.Load(code); ok {
		return p.(*page)
	}
	p, _ := b.pages.LoadOrStore(code, newPage(b, code, localize(b.home.reg, b.cat, code)))
	return p.(*page)
}

// code is the language of ctx (lang.With), else the bot's.
func (b *Book) code(ctx context.Context) string {
	code, ok := lang.From(ctx)
	if !ok && b.language != nil {
		code = b.language(ctx)
	}
	return b.in(code).code
}

// storeKey is the row of a key's override in one language. Persian keeps the
// bare key, so what owners wrote before there were languages is Persian and an
// earlier release reads it unchanged; it never looks at the other rows.
func storeKey(code, key string) string {
	if code == lang.Default {
		return key
	}
	return code + ":" + key
}

// splitKey is storeKey reversed.
func splitKey(stored string) (code, key string) {
	if c, k, ok := strings.Cut(stored, ":"); ok {
		return c, k
	}
	return lang.Default, stored
}

// only are the entries of one language, under their bare keys.
func only[T any](code string, all map[string]T) map[string]T {
	out := map[string]T{}
	for stored, v := range all {
		if c, key := splitKey(stored); c == code {
			out[key] = v
		}
	}
	return out
}

// elsewhere counts, by language, the texts and buttons the owner has changed
// there and not in code.
func (p *page) elsewhere(all map[string]Override) map[string]int {
	mine := only(p.code, all)
	out := map[string]int{}
	for _, stored := range slices.Sorted(maps.Keys(all)) {
		c, key := splitKey(stored)
		_, text := p.texts[key]
		_, button := p.buttons[key]
		if _, here := mine[key]; c != p.code && !here && (text || button) {
			out[c]++
		}
	}
	return out
}

// CheckLanguages is a product's catalogue test: every text and button of reg
// must be valid in every language of cat (markup, length, required values,
// button labels), and a complete language must translate every one.
func CheckLanguages(reg Registry, cat *lang.Bundle) error {
	base := localize(reg, cat, lang.Default)
	if err := base.Check(); err != nil {
		return err
	}
	var errs []error
	for _, l := range cat.Languages() {
		if l.Code == lang.Default {
			continue
		}
		if err := localize(base, cat, l.Code).Check(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", l.Code, err))
		}
		if l.Complete {
			errs = append(errs, untranslated(base, cat, l.Code)...)
		}
	}
	return errors.Join(errs...)
}

// untranslated lists the messages a declaration needs that code does not have
// itself. Sample rows of a dynamic list are not messages.
func untranslated(reg Registry, cat *lang.Bundle, code string) []error {
	var errs []error
	need := func(key string) {
		if _, ok := cat.Own(code, key); !ok {
			errs = append(errs, fmt.Errorf("bottext: %s lacks %q", code, key))
		}
	}
	for _, t := range reg.Texts {
		need(textMsg(t))
		need(textMsg(t) + ".title")
		need(textMsg(t) + ".when")
	}
	seen := map[string]bool{}
	for _, s := range reg.Screens {
		for _, row := range s.Rows {
			for _, btn := range row {
				if !btn.Data && !seen[btn.Key] {
					seen[btn.Key] = true
					need(buttonMsg(btn))
				}
			}
		}
	}
	return errs
}
