package bottext

import (
	"maps"
	"strings"

	"github.com/mrjvadi/products/kit/copycheck"
	"github.com/mrjvadi/products/kit/lang"
)

// Presets of "try with".
const (
	PresetLongName   = "long_name"
	PresetSymbols    = "symbols"
	PresetNoUsername = "no_username"
	PresetZero       = "zero_balance"
)

type textPreview struct {
	Nodes []Node `json:"nodes"`
	// Length is what the sample renders to; Longest what the limit is held against.
	Length  int      `json:"length"`
	Longest int      `json:"longest"`
	Problem *Problem `json:"problem,omitempty"`
}

type buttonPreview struct {
	Label   string   `json:"label"`
	Hidden  bool     `json:"hidden"`
	Problem *Problem `json:"problem,omitempty"`
}

type preview struct {
	Texts   map[string]textPreview   `json:"texts"`
	Buttons map[string]buttonPreview `json:"buttons"`
	// Problems are those of keyboards, by key ("~…").
	Problems map[string]*Problem `json:"problems"`
}

// preview draws every text and label as they would be with drafts, from Sample
// values only: no store write, no Telegram, no service call.
func (pg *page) preview(stored map[string]Override, drafts map[string]Override, preset string) preview {
	p := preview{Texts: map[string]textPreview{}, Buttons: map[string]buttonPreview{}, Problems: map[string]*Problem{}}
	all := scoped(pg.code, stored)
	bad := map[string]*Problem{}
	applied, problems := pg.apply(stored, drafts)
	for _, pr := range problems {
		bad[pr.Key] = pr
		if strings.HasPrefix(pr.Key, ownMark) {
			p.Problems[pr.Key] = pr
		}
	}
	for key, o := range applied {
		if _, ok := bad[key]; !ok {
			all[key] = o
		}
	}
	for _, t := range pg.reg.Texts {
		p.Texts[t.Key] = pg.previewText(t, all, preset, bad[t.Key])
	}
	for key, btn := range pg.buttons {
		o := all[key]
		out := buttonPreview{Label: btn.Default, Hidden: o.Hidden && !btn.Fixed, Problem: bad[key]}
		if o.Value != nil {
			out.Label = *o.Value
		}
		p.Buttons[key] = out
	}
	pg.previewOwn(p, all, drafts, preset)
	return p
}

func (pg *page) previewText(t Text, all map[string]Override, preset string, problem *Problem) textPreview {
	o := all[t.Key]
	src := t.Default
	if o.Value != nil {
		src = *o.Value
	}
	vars := byName(pg.shown(t))
	nodes, err := Parse(strings.TrimSpace(src))
	if err != nil {
		// A stored text that no longer parses: the bot sends the default.
		if nodes, err = Parse(t.Default); err != nil {
			return textPreview{Nodes: []Node{}, Problem: problem}
		}
	}
	words := pg.book.cat.Printer(pg.code)
	values := samples(vars, preset, words)
	for _, v := range vars {
		if o := all[v.button]; v.button != "" && o.Value != nil {
			values[v.Name] = copycheck.Words(*o.Value)
		}
	}
	filled := fill(nodes, vars, values, nil, false)
	out := textPreview{Nodes: filled, Length: units(plain(filled)), Problem: problem}
	walk(nodes, func(n *Node) {
		switch n.Type {
		case NodeVar:
			out.Longest += vars[n.Name].limit()
		case NodeKey:
			out.Longest += keyUnits
		case NodeText, NodeEmoji:
			out.Longest += units(n.Text)
		}
	})
	return out
}

// samples are the declared examples, bent by a preset.
func samples(vars map[string]Var, preset string, words lang.Printer) Values {
	out := Values{}
	for name, v := range vars {
		out[name] = v.Sample
		switch {
		case preset == PresetLongName && name == "first_name":
			out[name] = strings.Repeat(words.T("preview.long_name")+" ", 12)
		case preset == PresetSymbols && v.Kind == KindText:
			out[name] = `<b>{balance}</b> & {{currency.bitcoin}} "x" @y`
		case preset == PresetNoUsername && name == "username":
			out[name] = ""
		case preset == PresetZero && (v.Kind == KindMoney || v.Kind == KindNumber):
			out[name] = words.Int(0)
		}
	}
	return out
}

// previewOwn draws the messages of the owner's own buttons, drafts included
// even when they are refused.
func (pg *page) previewOwn(p preview, all, drafts map[string]Override, preset string) {
	sources := maps.Clone(all)
	maps.Copy(sources, drafts)
	for key, o := range sources {
		if !strings.HasPrefix(key, textPrefix) || o.Value == nil {
			continue
		}
		t := Text{Key: key, Default: *o.Value}
		out := pg.previewText(t, map[string]Override{}, preset, p.Problems[key])
		if out.Problem == nil {
			if _, err := checkText(t, pg.reg.Globals, *o.Value); err != nil {
				out.Problem, _ = asProblem(err)
			}
		}
		p.Texts[key] = out
	}
}
