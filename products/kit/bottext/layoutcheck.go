package bottext

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/mrjvadi/products/kit/emojilib"
)

// normaliseKeyboard checks a change under one of the "~" keys. None of them
// can be hidden, and an own button is never erased.
func (p *page) normaliseKeyboard(key string, o Override) (Override, error) {
	if o.Hidden {
		return Override{}, problem(CodeFixed, "")
	}
	kind, name, ok := splitKeyboardKey(key)
	if !ok {
		return Override{}, problem(CodeUnknownKey, "")
	}
	switch kind {
	case layoutPrefix:
		return p.normaliseLayout(name, o)
	case stylePrefix:
		return p.normaliseStyle(name, o)
	case iconPrefix:
		return p.normaliseIcon(name, o)
	}
	if !ownIDRE.MatchString(name) {
		return Override{}, problem(CodeUnknownKey, "")
	}
	switch {
	case kind == ownPrefix:
		return p.normaliseOwn(o)
	case o.Value == nil:
		return o, nil
	case kind == textPrefix:
		return p.normaliseOwnText(name, o)
	}
	label, err := checkLabel(*o.Value)
	o.Value = &label
	return o, err
}

func splitKeyboardKey(key string) (prefix, name string, ok bool) {
	for _, prefix := range []string{layoutPrefix, ownPrefix, stylePrefix, labelPrefix, textPrefix, iconPrefix} {
		if name, ok := strings.CutPrefix(key, prefix); ok {
			return prefix, name, name != ""
		}
	}
	return "", "", false
}

func (p *page) normaliseStyle(key string, o Override) (Override, error) {
	btn, ok := p.buttons[key]
	if !ok || o.Value != nil && !knownStyle(*o.Value) {
		return Override{}, problem(CodeUnknownKey, "")
	}
	if o.Value != nil && (*o.Value == btn.Style || *o.Value == styleNone && btn.Style == "") {
		o.Value = nil
	}
	return o, nil
}

func (p *page) normaliseOwn(o Override) (Override, error) {
	if o.Value == nil {
		return Override{}, problem(CodeFixed, "")
	}
	own, ok := decode[OwnButton](o)
	if !ok || own.Style != "" && !knownStyle(own.Style) || own.Icon != "" && !emojilib.ValidID(own.Icon) {
		return Override{}, problem(CodeBadOwn, "")
	}
	switch own.Kind {
	case OwnLink:
		own.URL, own.Screen = strings.TrimSpace(own.URL), ""
		if !safeLink(own.URL) {
			return Override{}, problem(CodeBadLink, own.URL)
		}
	case OwnScreen:
		own.URL = ""
		if p.screens[own.Screen].Target == "" {
			return Override{}, problem(CodeBadTarget, own.Screen)
		}
	case OwnText:
		own.URL, own.Screen = "", ""
	default:
		return Override{}, problem(CodeBadOwn, "")
	}
	if own.Style == styleNone {
		own.Style = ""
	}
	o.Value = encode(own)
	return o, nil
}

func (p *page) normaliseOwnText(id string, o Override) (Override, error) {
	nodes, err := checkText(p.ownText(id), p.reg.Globals, *o.Value)
	if err != nil {
		return Override{}, err
	}
	src := Source(nodes)
	o.Value = &src
	return o, nil
}

// screenKeys are the declared buttons of a screen and whether it has data rows.
func screenKeys(s Screen) (keys map[string]Button, data bool) {
	keys = map[string]Button{}
	for _, row := range s.Rows {
		for _, btn := range row {
			if btn.Data {
				data = true
				continue
			}
			keys[btn.Key] = btn
		}
	}
	return keys, data
}

func (p *page) normaliseLayout(screen string, o Override) (Override, error) {
	s, ok := p.screens[screen]
	if !ok || s.NoKeys {
		return Override{}, problem(CodeUnknownKey, "")
	}
	if o.Value == nil {
		return o, nil
	}
	var lay Layout
	if err := json.Unmarshal([]byte(*o.Value), &lay); err != nil {
		return Override{}, problem(CodeBadLayout, "")
	}
	clean, err := checkLayout(s, lay)
	if err != nil {
		return Override{}, err
	}
	o.Value = encode(clean)
	if d := declaredLayout(s); len(clean.Off) == 0 && slices.EqualFunc(d.Rows, clean.Rows, slices.Equal[[]string]) {
		o.Value = nil
	}
	return o, nil
}

// checkLayout is what a keyboard must satisfy on its own: known items, each
// once, nothing locked left out and Telegram's limits.
func checkLayout(s Screen, lay Layout) (Layout, error) {
	keys, data := screenKeys(s)
	rows, seen, err := checkRows(s, lay.Rows)
	out := Layout{Rows: rows, Off: []string{}}
	if err != nil {
		return out, err
	}
	if out.Off, err = checkOff(keys, seen, lay.Off); err != nil {
		return out, err
	}
	return out, checkRequired(keys, data, seen)
}

// checkRows are the placed items, without empty rows.
func checkRows(s Screen, rows [][]string) (kept [][]string, seen map[string]bool, err error) {
	keys, data := screenKeys(s)
	kept, seen = [][]string{}, map[string]bool{}
	total, width := 0, MaxRowInline
	if s.Reply {
		width = MaxRowReply
	}
	for _, row := range rows {
		for _, id := range row {
			_, product := keys[id]
			if !product && !isOwnItem(id) && (id != dataItem || !data) || seen[id] {
				return kept, seen, problem(CodeBadLayout, id)
			}
			seen[id] = true
		}
		if len(row) > width {
			return kept, seen, problem(CodeRowFull, "")
		}
		if total += len(row); len(row) > 0 {
			kept = append(kept, row)
		}
	}
	if total > MaxKeys {
		return kept, seen, problem(CodeTooMany, "")
	}
	return kept, seen, nil
}

func isOwnItem(id string) bool {
	name, ok := strings.CutPrefix(id, ownMark)
	return ok && ownIDRE.MatchString(name)
}

// checkOff are the product buttons taken off: declared, not also placed and
// not locked.
func checkOff(keys map[string]Button, placed map[string]bool, off []string) ([]string, error) {
	out := []string{}
	for _, id := range off {
		btn, ok := keys[id]
		if !ok || placed[id] || slices.Contains(out, id) {
			return out, problem(CodeBadLayout, id)
		}
		if btn.Fixed {
			return out, problem(CodeFixed, btn.Default)
		}
		out = append(out, id)
	}
	return out, nil
}

// checkRequired refuses a keyboard without a locked button or its data rows.
func checkRequired(keys map[string]Button, data bool, placed map[string]bool) error {
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if keys[key].Fixed && !placed[key] {
			return problem(CodeFixed, keys[key].Default)
		}
	}
	if data && !placed[dataItem] {
		return problem(CodeBadLayout, dataItem)
	}
	return nil
}
