package bottext

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// What the panel reads about keyboards.

type ownView struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	URL     string `json:"url"`
	Screen  string `json:"screen"`
	Style   string `json:"style"`
	Icon    string `json:"icon"`
	Removed bool   `json:"removed"`
	// Label and Text are this language's; the fallbacks are what the bot sends
	// while it has none.
	Label         *string `json:"label"`
	LabelFallback string  `json:"label_fallback"`
	Text          *string `json:"text"`
	TextFallback  string  `json:"text_fallback"`
}

type targetView struct {
	Screen string `json:"screen"`
	Title  string `json:"title"`
}

type limitsView struct {
	RowInline int `json:"row_inline"`
	RowReply  int `json:"row_reply"`
	Total     int `json:"total"`
	Own       int `json:"own"`
}

type keyboardsView struct {
	Own     []ownView    `json:"own"`
	Targets []targetView `json:"targets"`
	Limits  limitsView   `json:"limits"`
	// OwnOn is the feature switch of own buttons.
	OwnOn bool `json:"own_on"`
	// Emoji: the panel may offer the custom emoji picker.
	Emoji bool `json:"emoji"`
	// OwnVars are the values the message of an own button may use.
	OwnVars []Var `json:"own_vars"`
}

// shownLayout is a screen's keyboard as the panel draws it: the stored
// arrangement, without what no longer exists and with what is new.
func shownLayout(s Screen, all map[string]Override) (lay Layout, custom bool) {
	declared := declaredLayout(s)
	stored, custom := decode[Layout](all[layoutPrefix+s.ID])
	if !custom {
		stored = declared
	}
	keys, _ := screenKeys(s)
	off := []string{}
	for _, row := range s.Rows {
		for _, btn := range row {
			if btn.Data || slices.Contains(off, btn.Key) {
				continue
			}
			if !btn.Fixed && (all[btn.Key].Hidden || slices.Contains(stored.Off, btn.Key)) {
				off = append(off, btn.Key)
			}
		}
	}
	stored.Off = off
	built := make([][]cell[string], len(declared.Rows))
	for i, row := range declared.Rows {
		for _, id := range row {
			c := cell[string]{v: id}
			if id != dataItem {
				c.key, c.locked, c.back = id, keys[id].Fixed, isBack(keys[id])
			}
			built[i] = append(built[i], c)
		}
	}
	rows := values(arrange(stored, built, func(id string) (cell[string], bool) {
		own, ok := decode[OwnButton](all[ownPrefix+id])
		return cell[string]{v: ownMark + id}, ok && !own.Removed
	}))
	return Layout{Rows: rows, Off: off}, custom
}

// first is the value of key in the first language that has one.
func (p *page) fallbackValue(all map[string]Override, key string) string {
	for _, l := range p.book.cat.Languages() {
		if o := all[storeKey(l.Code, key)]; o.Value != nil && l.Code != p.code {
			return *o.Value
		}
	}
	return ""
}

func (p *page) keyboards(all map[string]Override, ui string) keyboardsView {
	v := keyboardsView{Own: []ownView{}, Targets: []targetView{}, OwnVars: []Var{},
		Limits: limitsView{RowInline: MaxRowInline, RowReply: MaxRowReply, Total: MaxKeys, Own: MaxOwn}}
	word := p.panelWords(ui)
	for _, s := range p.reg.Screens {
		if s.Target != "" {
			v.Targets = append(v.Targets, targetView{Screen: s.ID, Title: word("target."+s.ID, p.book.home.screens[s.ID].Target)})
		}
	}
	for _, g := range p.shown(Text{}) {
		g.Label = word("var."+g.Name+".label", cmp.Or(byName(p.book.home.reg.Globals)[g.Name].Label, g.Label))
		v.OwnVars = append(v.OwnVars, g)
	}
	mine := scoped(p.code, all)
	for _, key := range slices.Sorted(maps.Keys(all)) {
		id, ok := strings.CutPrefix(key, ownPrefix)
		own, decoded := decode[OwnButton](all[key])
		if !ok || !decoded {
			continue
		}
		v.Own = append(v.Own, ownView{ID: id, Kind: own.Kind, URL: own.URL, Screen: own.Screen, Style: own.Style, Icon: own.Icon,
			Removed: own.Removed, Label: mine[labelPrefix+id].Value, LabelFallback: p.fallbackValue(all, labelPrefix+id),
			Text: mine[textPrefix+id].Value, TextFallback: p.fallbackValue(all, textPrefix+id)})
	}
	return v
}
