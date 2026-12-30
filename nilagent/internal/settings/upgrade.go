package settings

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
)

// NameEN is the default name for English readers.
const NameEN = "Nil"

// NameFA is the default name, in Persian.
//
//go:embed name.fa.txt
var NameFA string //nolint:gochecknoglobals // embedded, never written

// NameIn is the persona's name for a reader of lang ("fa" or "en"): the default
// name is written in their alphabet, a chosen one as it is.
func (p Persona) NameIn(lang string) string {
	if p.Name != NameFA && p.Name != NameEN {
		return p.Name
	}
	if lang == "en" {
		return NameEN
	}
	return NameFA
}

// Decode reads a stored document over base, so that fields added since it was
// written keep their default. A version 1 document has no group mode: groups
// switched on there become the approved ones.
func Decode(doc []byte, base *Settings) error {
	base.Groups.Mode = ""
	if err := json.Unmarshal(doc, base); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if base.Groups.Mode == "" {
		base.Groups.Mode = GroupsAll
		if base.Groups.Enabled {
			base.Groups.Mode = GroupsApproved
		}
	}
	base.Groups.Enabled = base.Groups.Mode != GroupsOff
	return nil
}

// Over reads a panel's new document over the stored one: what it leaves out
// keeps its value. A version 1 panel sends no group mode, only the switch.
func Over(body []byte, stored Settings) (Settings, error) {
	out := stored
	out.Version, out.Groups.Mode = 0, ""
	out.Groups.ChatIDs = append([]int64{}, stored.Groups.ChatIDs...)
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return Settings{}, fmt.Errorf("settings: %w", err)
	}
	if out.Groups.Mode != "" {
		return out, nil
	}
	switch {
	case !out.Groups.Enabled:
		out.Groups.Mode = GroupsOff
	case stored.Groups.Mode == GroupsOff:
		out.Groups.Mode = GroupsApproved
	default:
		out.Groups.Mode = stored.Groups.Mode
	}
	return out, nil
}
