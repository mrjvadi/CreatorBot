// Package features is the on/off switches of a product's capabilities: the
// fixed catalogue a product declares, where each switch is kept, how it is read
// and the panel's two endpoints.
//
// A switch is a row of the product's settings table ("feature.<key>"), or, when
// the capability already had a setting, that very row (a Backing), so there is
// never a second key for one thing.
package features

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Prefix starts the settings key of a feature that has no older key.
const Prefix = "feature."

// The stored values. "" means "back to the default".
const (
	ValueOff = "0"
	ValueOn  = "1"
)

var (
	// ErrUnknownKey is a key outside the catalogue.
	ErrUnknownKey = errors.New("features: unknown key")
	// ErrBadValue is a value that is not "0", "1" or "".
	ErrBadValue = errors.New("features: the value must be 0, 1 or empty")
)

// Feature is one switchable capability.
type Feature struct {
	Key   string
	Group string
	// GroupMsg is the catalogue key of Group. The name, help and warning are
	// under "feature.<key>", ".help" and ".warn" (see In).
	GroupMsg string
	// Fa is the name and HelpFa one line saying what switching it off does.
	Fa     string
	HelpFa string
	// Default is the state nobody has chosen.
	Default bool
	// Parent is the key of the feature this one is part of: while that one is
	// off, this one is off too and keeps its own value. A parent is listed
	// before its children.
	Parent string
	// Warn is what will stop working, shown for confirmation before switching
	// off; empty: no confirmation.
	Warn string
	// Backing keeps the state in rows that already exist; nil keeps it under
	// Prefix+Key.
	Backing Backing
}

// SettingKey is the row a plain feature is kept in.
func (f Feature) SettingKey() string { return Prefix + f.Key }

func (f Feature) backing() Backing {
	if f.Backing != nil {
		return f.Backing
	}
	return Toggle(f.SettingKey())
}

// state is whether the feature is on in these stored rows.
func (f Feature) state(rows map[string]string) bool {
	if on, chosen := f.backing().State(rows); chosen {
		return on
	}
	return f.Default
}

// Catalogue is every feature of a product, in the order the panel shows them.
type Catalogue []Feature

var keyPattern = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// Check refuses a catalogue with a malformed, doubled or unnamed entry, or a
// parent that is not listed before its child.
func (c Catalogue) Check() error {
	seen := map[string]bool{}
	for _, f := range c {
		if !keyPattern.MatchString(f.Key) || seen[f.Key] || f.Fa == "" || f.HelpFa == "" || f.Group == "" || f.Parent != "" && !seen[f.Parent] {
			return fmt.Errorf("features: bad catalogue entry %q", f.Key)
		}
		seen[f.Key] = true
	}
	return nil
}

// Find returns the feature of a key.
func (c Catalogue) Find(key string) (Feature, bool) {
	i := slices.IndexFunc(c, func(f Feature) bool { return f.Key == key })
	if i < 0 {
		return Feature{}, false
	}
	return c[i], true
}

// Validate accepts a listed key with "0", "1" or "".
func (c Catalogue) Validate(key, value string) error {
	if _, ok := c.Find(key); !ok {
		return fmt.Errorf("%w: %s", ErrUnknownKey, key)
	}
	if value != "" && value != ValueOff && value != ValueOn {
		return fmt.Errorf("%w (%s)", ErrBadValue, key)
	}
	return nil
}

// Read is the state of every feature given the stored settings rows.
func (c Catalogue) Read(rows map[string]string) Set {
	s := Set{on: make(map[string]bool, len(c)), own: make(map[string]bool, len(c))}
	for _, f := range c {
		s.own[f.Key] = f.state(rows)
		s.on[f.Key] = s.own[f.Key] && (f.Parent == "" || s.on[f.Parent])
	}
	return s
}

// Set is the state of a catalogue at one moment.
type Set struct{ on, own map[string]bool }

// On reports whether key works now: its own switch and those of its parents. A
// key outside the catalogue is off.
func (s Set) On(key string) bool { return s.on[key] }

// Own is the feature's own switch, whatever its parents say.
func (s Set) Own(key string) bool { return s.own[key] }
