package lang

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

var placeholder = regexp.MustCompile(`\{[a-z][a-z0-9_]*\}`)

// Check reports what a catalogue test must refuse: a language marked complete
// that lacks a key another language has, and a translation whose named values
// differ from the Persian (or English) ones. A plural form may leave {count}
// out, as "one day" does.
func (b *Bundle) Check() error {
	keys := map[string]bool{}
	for _, m := range b.messages {
		for k := range m {
			keys[k] = true
		}
	}
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if strings.HasSuffix(key, formerSuffix) {
			continue // each language has its own history
		}
		ref, ok := b.messages[Default][key]
		if !ok {
			ref = b.messages[fallback][key]
		}
		for _, l := range b.Languages() {
			m, ok := b.messages[l.Code][key]
			switch {
			case !ok && l.Complete:
				errs = append(errs, fmt.Errorf("lang: %s lacks %q", l.Code, key))
			case ok && !slices.Equal(names(ref, ref.forms != nil || m.forms != nil), names(m, ref.forms != nil || m.forms != nil)):
				errs = append(errs, fmt.Errorf("lang: %s %q has the values %v, not %v", l.Code, key, names(m, false), names(ref, false)))
			}
		}
	}
	return errors.Join(errs...)
}

// names are the values a message uses; where either side has plural forms,
// {count} is left out of the comparison.
func names(m message, plural bool) []string {
	texts := []string{m.text}
	if m.forms != nil {
		texts = slices.Collect(maps.Values(m.forms))
	}
	set := map[string]bool{}
	for _, t := range texts {
		for _, n := range placeholder.FindAllString(t, -1) {
			if !plural || n != "{count}" {
				set[n] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}
