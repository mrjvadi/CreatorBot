// Package units converts physical units by fixed factors.
package units

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

//go:embed units.json
var file []byte //nolint:gochecknoglobals // embedded, never written

type unit struct {
	Kind   string
	Factor float64 // of the kind's base unit
}

var table = sync.OnceValue(func() map[string]unit { //nolint:gochecknoglobals // read once from the embedded file
	var kinds map[string]map[string]float64
	_ = json.Unmarshal(file, &kinds) // the embedded file is checked by a test
	out := map[string]unit{}
	for kind, list := range kinds {
		for name, f := range list {
			out[name] = unit{kind, f}
		}
	}
	return out
})

// Names are the units that can be converted.
func Names() []string {
	out := []string{"c", "f", "k"}
	for n := range table() {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Convert gives v of from in to; false when they are not of one kind.
func Convert(v float64, from, to string) (float64, bool) {
	from, to = strings.ToLower(strings.TrimSpace(from)), strings.ToLower(strings.TrimSpace(to))
	if c, ok := celsius(v, from); ok {
		return degrees(c, to)
	}
	a, okA := table()[from]
	b, okB := table()[to]
	if !okA || !okB || a.Kind != b.Kind {
		return 0, false
	}
	return v * a.Factor / b.Factor, true
}

func celsius(v float64, from string) (float64, bool) {
	switch from {
	case "c":
		return v, true
	case "f":
		return (v - 32) * 5 / 9, true
	case "k":
		return v - 273.15, true
	}
	return 0, false
}

func degrees(c float64, to string) (float64, bool) {
	switch to {
	case "c":
		return c, true
	case "f":
		return c*9/5 + 32, true
	case "k":
		return c + 273.15, true
	}
	return 0, false
}
