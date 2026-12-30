package bottext

import (
	"maps"
	"slices"
	"strings"
)

// apply validates changes against every stored override and returns them in
// their stored form, under bare keys. Every problem is reported.
func (p *page) apply(all, changes map[string]Override) (map[string]Override, []*Problem) {
	current := scoped(p.code, all)
	out := make(map[string]Override, len(changes))
	var problems []*Problem
	for _, key := range slices.Sorted(maps.Keys(changes)) {
		o, err := p.normalise(key, changes[key])
		if err != nil {
			pr, ok := asProblem(err)
			if !ok {
				pr = problem(CodeUnknownKey, "")
			}
			pr.Key = key
			problems = append(problems, pr)
			continue
		}
		out[key] = o
	}
	if len(problems) == 0 {
		problems = p.checkKeyboards(all, current, out)
	}
	return out, problems
}

// normalise checks one change. A value equal to the default is stored as no
// value, so a later better default reaches the owner.
func (p *page) normalise(key string, o Override) (Override, error) {
	if strings.HasPrefix(key, ownMark) {
		return p.normaliseKeyboard(key, o)
	}
	if t, ok := p.texts[key]; ok {
		return p.normaliseText(t, o)
	}
	btn, ok := p.buttons[key]
	if !ok {
		return Override{}, problem(CodeUnknownKey, "")
	}
	if o.Hidden && btn.Fixed {
		return Override{}, problem(CodeFixed, "")
	}
	if o.Value != nil {
		label, err := checkLabel(*o.Value)
		if err != nil {
			return Override{}, err
		}
		o.Value = keep(label, btn.Default)
	}
	return o, nil
}

func (p *page) normaliseText(t Text, o Override) (Override, error) {
	if o.Hidden {
		return Override{}, problem(CodeFixed, "")
	}
	if o.Value == nil {
		return o, nil
	}
	nodes, err := checkText(t, p.reg.vars(t), *o.Value)
	if err != nil {
		return Override{}, err
	}
	def, err := Parse(strings.TrimSpace(t.Default))
	if err != nil {
		return Override{}, err
	}
	o.Value = keep(Source(nodes), Source(def))
	return o, nil
}

func keep(value, def string) *string {
	if value == def {
		return nil
	}
	return &value
}
