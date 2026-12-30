package bottext

import (
	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/panelapi"
)

// The JSON the panel reads. Lists are never null.

type textView struct {
	Key      string   `json:"key"`
	Group    string   `json:"group"`
	Title    string   `json:"title"`
	When     string   `json:"when"`
	Default  string   `json:"default"`
	Value    *string  `json:"value"`
	Max      int      `json:"max"`
	Required []string `json:"required"`
	Vars     []Var    `json:"vars"`
	Failure  *Failure `json:"failure,omitempty"`
}

type buttonView struct {
	Key     string  `json:"key"`
	Default string  `json:"default"`
	Value   *string `json:"value"`
	Hidden  bool    `json:"hidden"`
	Fixed   bool    `json:"fixed"`
	// Why says why a fixed button is needed.
	Why LockReason `json:"why"`
	// Style is the declared colour, Color the owner's ("none" takes it away).
	Style string `json:"style"`
	Color string `json:"color"`
	// Icon is the custom emoji id before the label, "" for none.
	Icon string `json:"icon"`
	// Off: a feature switch keeps the bot from sending it now.
	Off     bool     `json:"off"`
	Failure *Failure `json:"failure,omitempty"`
}

type keyView struct {
	Key string `json:"key"`
	To  string `json:"to"`
	// Label is set for a sample row only; other labels are in buttons.
	Label string `json:"label,omitempty"`
}

type screenView struct {
	ID    string      `json:"id"`
	Text  string      `json:"text"`
	Reply bool        `json:"reply"`
	Rows  [][]keyView `json:"rows"`
	// Layout is the keyboard in force by item: a button key, "~id" of an own
	// button or "@data"; Default is the declared one.
	Layout  Layout `json:"layout"`
	Default Layout `json:"default"`
	Custom  bool   `json:"custom"`
	Confirm bool   `json:"confirm"`
	NoKeys  bool   `json:"no_keys,omitempty"`
}

type view struct {
	Version int64        `json:"version"`
	Start   string       `json:"start"`
	Texts   []textView   `json:"texts"`
	Buttons []buttonView `json:"buttons"`
	Screens []screenView `json:"screens"`
	// Lang is the language shown and edited, BotLang the one the bot speaks.
	Lang      string      `json:"lang"`
	BotLang   string      `json:"bot_lang"`
	Languages []lang.Lang `json:"languages"`
	keyboardsView
	// Elsewhere counts, by language, what the owner changed there only.
	Elsewhere map[string]int `json:"elsewhere"`
}

// panelWords are the titles and names of p in the panel's language ui; what a
// catalogue does not have stays as declared.
func (p *page) panelWords(ui string) func(key, declared string) string {
	return func(key, declared string) string {
		if s, ok := p.book.cat.Own(ui, key); ok && ui != p.book.home.code {
			return s
		}
		return declared
	}
}

// view is the page as the panel reads it; ui is the panel's own language, ""
// for Persian.
func (p *page) view(s Snapshot, failures map[string]Failure, ui string) view {
	v := view{Version: s.Version, Start: p.reg.Start, Texts: []textView{}, Buttons: []buttonView{}, Screens: []screenView{},
		Lang: p.code, Languages: p.book.offered, Elsewhere: p.elsewhere(s.Overrides), keyboardsView: p.keyboards(s.Overrides, ui)}
	all := scoped(p.code, s.Overrides)
	overrides, failures := only(p.code, s.Overrides), only(p.code, failures)
	failed := func(key string) *Failure {
		if f, ok := failures[key]; ok {
			return &f
		}
		return nil
	}
	word := p.panelWords(ui)
	home := p.book.home
	for _, t := range p.reg.Texts {
		base := home.texts[t.Key]
		vars := p.shown(t)
		for i := range vars {
			vars[i].Label = word("var."+vars[i].Name+".label", home.label(base, vars[i]))
		}
		v.Texts = append(v.Texts, textView{Key: t.Key, Group: word("group."+base.Group, base.Group),
			Title: word(textMsg(t)+".title", base.Title), When: word(textMsg(t)+".when", base.When), Default: t.Default,
			Value: overrides[t.Key].Value, Max: t.max(), Required: panelapi.List(t.Required),
			Vars: panelapi.List(vars), Failure: failed(t.Key)})
	}
	seen := map[string]bool{}
	for _, sc := range p.reg.Screens {
		out := screenView{ID: sc.ID, Text: sc.Text, Reply: sc.Reply, Rows: [][]keyView{}, Default: declaredLayout(sc), Confirm: sc.Confirm, NoKeys: sc.NoKeys}
		out.Layout, out.Custom = shownLayout(sc, all)
		for _, row := range sc.Rows {
			keys := []keyView{}
			for _, btn := range row {
				k := keyView{Key: btn.Key, To: btn.To}
				switch {
				case btn.Data:
					k.Label = btn.Default
				case !seen[btn.Key]:
					seen[btn.Key] = true
					o := overrides[btn.Key]
					v.Buttons = append(v.Buttons, buttonView{Key: btn.Key, Default: btn.Default, Value: o.Value,
						Hidden: o.Hidden, Fixed: btn.Fixed, Why: btn.Why, Style: btn.Style,
						Color: deref(all[stylePrefix+btn.Key].Value), Icon: deref(all[iconPrefix+btn.Key].Value), Failure: failed(btn.Key)})
				}
				keys = append(keys, k)
			}
			out.Rows = append(out.Rows, keys)
		}
		v.Screens = append(v.Screens, out)
	}
	return v
}

// label is the Persian name of a value of t.
func (p *page) label(t Text, v Var) string {
	if d, ok := byName(p.reg.vars(t))[v.Name]; ok {
		return d.Label
	}
	return v.Label
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
