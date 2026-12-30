package agent

import (
	"encoding/json"
	"net/url"
	"strings"
)

// detail is the part of a call's arguments worth showing while it runs.
func detail(arguments string) string {
	var a struct {
		Query string   `json:"query"`
		URL   string   `json:"url"`
		Items []string `json:"items"`
	}
	if json.Unmarshal([]byte(arguments), &a) != nil {
		return ""
	}
	if len(a.Items) > 0 {
		return short(strings.Join(a.Items, " "))
	}
	if a.Query != "" {
		return short(a.Query)
	}
	// Only the host: the rest of an address may carry anything.
	if u, err := url.Parse(a.URL); err == nil && u.Host != "" {
		return u.Host
	}
	return short(a.URL)
}

func short(s string) string {
	r := []rune(s)
	if len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}
