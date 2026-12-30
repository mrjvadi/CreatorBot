package bottext

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/mrjvadi/products/kit/copycheck"
	"github.com/mrjvadi/products/kit/lang"
)

var notName = regexp.MustCompile(`[^a-z0-9_]+`)

// buttonVar is the name of the value holding a button's label.
func buttonVar(key string) string {
	return "btn_" + notName.ReplaceAllString(strings.ToLower(strings.TrimPrefix(key, "btn.")), "_")
}

// withButtonVars gives every text the values naming its buttons, in the words
// of code; reg is already in that language.
func withButtonVars(reg Registry, cat *lang.Bundle, code string) Registry {
	labels, named := map[string]string{}, map[string][]string{}
	for _, s := range reg.Screens {
		for _, row := range s.Rows {
			for _, btn := range row {
				if !btn.Data {
					labels[btn.Key] = btn.Default
					named[s.Text] = append(named[s.Text], btn.Key)
				}
			}
		}
	}
	words := cat.Printer(code)
	reg.Texts = slices.Clone(reg.Texts)
	for i, t := range reg.Texts {
		vars := slices.DeleteFunc(slices.Clone(t.Vars), func(v Var) bool { return v.button != "" })
		for _, key := range append(slices.Clone(named[t.Key]), t.Buttons...) {
			label := copycheck.Words(labels[key])
			name := buttonVar(key)
			if label == "" || slices.ContainsFunc(vars, func(v Var) bool { return v.Name == name }) {
				continue
			}
			vars = append(vars, Var{Name: name, Label: words.T("var.button.label", lang.V{"name": label}),
				Sample: label, Kind: KindText, Max: MaxLabel, button: key})
		}
		reg.Texts[i].Vars = vars
	}
	return reg
}

// withButtons adds to values the labels in force of the buttons t names.
func (p *page) withButtons(ctx context.Context, t Text, values Values) Values {
	out := values
	cloned := false
	for _, v := range t.Vars {
		if v.button == "" {
			continue
		}
		if _, given := values[v.Name]; given {
			continue
		}
		if !cloned {
			out, cloned = Values{}, true
			maps.Copy(out, values)
		}
		label, _ := p.book.Label(ctx, v.button)
		out[v.Name] = copycheck.Words(label)
	}
	return out
}

// demo leaves out of the screens the buttons the bot does not send now; they
// stay in the list of buttons the owner edits.
func (b *Book) demo(ctx context.Context, v view) view {
	if b.visible == nil {
		return v
	}
	data := map[string]bool{}
	for _, s := range b.home.reg.Screens {
		for _, row := range s.Rows {
			for _, btn := range row {
				data[btn.Key] = data[btn.Key] || btn.Data
			}
		}
	}
	for i, s := range v.Screens {
		rows := [][]keyView{}
		for _, row := range s.Rows {
			row = slices.DeleteFunc(row, func(k keyView) bool { return !data[k.Key] && !b.visible(ctx, k.Key) })
			if len(row) > 0 {
				rows = append(rows, row)
			}
		}
		v.Screens[i].Rows = rows
	}
	return v
}
