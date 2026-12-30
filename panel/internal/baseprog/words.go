package baseprog

import (
	_ "embed"
	"encoding/json"
	"strings"
)

// The reasons an admin is given when a service cannot be switched on or
// checked. They are words, so they live in the catalogue, not in the code.

//go:embed lang/fa.json
var catalogueFA []byte

var words = func() map[string]string {
	m := map[string]string{}
	if err := json.Unmarshal(catalogueFA, &m); err != nil {
		panic("baseprog: lang/fa.json: " + err.Error())
	}
	return m
}()

// Text is the Persian message of key; pairs are placeholder names and values.
func Text(key string, pairs ...string) string {
	out := words[key]
	for i := 0; i+1 < len(pairs); i += 2 {
		out = strings.ReplaceAll(out, "{"+pairs[i]+"}", pairs[i+1])
	}
	return out
}
