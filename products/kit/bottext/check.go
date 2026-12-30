package bottext

import (
	"errors"
	"fmt"
	"regexp"
)

var (
	keyRE  = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)*$`)
	nameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

func asProblem(err error) (*Problem, bool) {
	var p *Problem
	ok := errors.As(err, &p)
	return p, ok
}

// Check reports every mistake in a declaration. A product calls it in a test:
// each Var has a label and a sample, each default parses, keeps its Required
// values and fits the limit with the longest values, screens lead to screens
// that exist and no keyboard has two equal labels.
func (r Registry) Check() error {
	c := &checker{r: r, texts: map[string]bool{}, screens: map[string]bool{}, buttons: map[string]Button{}}
	for _, v := range r.Globals {
		c.variable("globals", v)
	}
	for _, t := range r.Texts {
		c.text(t)
	}
	for _, s := range r.Screens {
		if s.ID == "" || c.screens[s.ID] {
			c.failf("screen %q: empty or declared twice", s.ID)
		}
		c.screens[s.ID] = true
	}
	for _, s := range r.Screens {
		c.screen(s)
	}
	if !c.screens[r.Start] {
		c.failf("start screen %q does not exist", r.Start)
	}
	return errors.Join(c.errs...)
}

type checker struct {
	r       Registry
	texts   map[string]bool
	screens map[string]bool
	buttons map[string]Button
	errs    []error
}

func (c *checker) failf(format string, a ...any) {
	c.errs = append(c.errs, fmt.Errorf("bottext: "+format, a...))
}

func (c *checker) variable(where string, v Var) {
	switch {
	case !nameRE.MatchString(v.Name):
		c.failf("%s: bad value name %q", where, v.Name)
	case v.Label == "" || v.Sample == "":
		c.failf("%s: value %q needs a label and a sample", where, v.Name)
	case v.Kind != KindText && v.Kind != KindMoney && v.Kind != KindNumber && v.Kind != KindDate && v.Kind != KindCode:
		c.failf("%s: value %q has no kind", where, v.Name)
	case units(v.Sample) > v.limit():
		c.failf("%s: the sample of %q is longer than its limit", where, v.Name)
	}
}

func (c *checker) text(t Text) {
	if !keyRE.MatchString(t.Key) || c.texts[t.Key] {
		c.failf("text %q: bad or repeated key", t.Key)
	}
	c.texts[t.Key] = true
	if t.Group == "" || t.Title == "" || t.When == "" {
		c.failf("text %q: group, title and when are required", t.Key)
	}
	if t.max() > MaxMessage {
		c.failf("text %q: Max is over %d", t.Key, MaxMessage)
	}
	seen := map[string]bool{}
	for _, v := range t.Vars {
		c.variable(t.Key, v)
		if seen[v.Name] {
			c.failf("text %q: value %q twice", t.Key, v.Name)
		}
		seen[v.Name] = true
	}
	vars := byName(c.r.vars(t))
	for _, name := range t.Required {
		if _, ok := vars[name]; !ok {
			c.failf("text %q: required value %q is not declared", t.Key, name)
		}
	}
	if _, err := checkText(t, c.r.vars(t), t.Default); err != nil {
		c.failf("text %q: default: %w", t.Key, err)
	}
}

func (c *checker) screen(s Screen) {
	if !c.texts[s.Text] {
		c.failf("screen %q: unknown text %q", s.ID, s.Text)
	}
	labels := map[string]bool{}
	for _, row := range s.Rows {
		for _, b := range row {
			c.button(s.ID, b)
			if labels[b.Default] {
				c.failf("screen %q: two buttons labelled %q", s.ID, b.Default)
			}
			labels[b.Default] = true
		}
	}
}

func (c *checker) button(screen string, b Button) {
	if b.To != "" && b.To != BackScreen && !c.screens[b.To] {
		c.failf("screen %q: button %q leads to unknown screen %q", screen, b.Key, b.To)
	}
	if b.Data {
		return
	}
	if !keyRE.MatchString(b.Key) || c.texts[b.Key] {
		c.failf("screen %q: button key %q is bad or also a text key", screen, b.Key)
	}
	if l, err := checkLabel(b.Default); err != nil || l != b.Default {
		c.failf("screen %q: button %q has a bad default label", screen, b.Key)
	}
	// One key is one owner setting, so every place must declare it alike.
	if old, ok := c.buttons[b.Key]; ok && (old.Default != b.Default || old.Fixed != b.Fixed) {
		c.failf("button %q is declared in two different ways", b.Key)
	}
	c.buttons[b.Key] = b
}
