package scrub

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// minKnown is the shortest value replaced wherever it appears: anything
// shorter would take ordinary words with it.
const minKnown = 6

var secretName = regexp.MustCompile(`(?i)TOKEN|SECRET|KEY|PASS|SEED|DSN|URL|SETTINGS|CRED|AUTH`) //nolint:gochecknoglobals // compiled once

// FromEnv returns the secret values of a container environment (KEY=VALUE),
// so that a container printing its own or a neighbour's configuration gives
// nothing away whatever the shape of the value.
func FromEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if !secretName.MatchString(name) || len(value) < minKnown {
			continue
		}
		out = append(out, values(value)...)
	}
	return out
}

func values(v string) []string {
	var doc map[string]any
	if json.Unmarshal([]byte(v), &doc) == nil {
		return leaves(doc)
	}
	if u, err := url.Parse(v); err == nil && u.Host != "" {
		// An address without credentials is not a secret, and replacing it
		// would hide which dependency failed.
		pw, ok := u.User.Password()
		switch {
		case ok:
			return []string{v, pw}
		case u.User != nil:
			return []string{v, u.User.Username()}
		}
		return nil
	}
	return []string{v}
}

func leaves(node any) []string {
	var out []string
	switch n := node.(type) {
	case string:
		out = append(out, n)
	case map[string]any:
		for _, c := range n {
			out = append(out, leaves(c)...)
		}
	case []any:
		for _, c := range n {
			out = append(out, leaves(c)...)
		}
	}
	return out
}
