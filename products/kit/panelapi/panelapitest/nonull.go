// Package panelapitest checks the JSON a panel API sends against the rule
// the web panels rely on: a list field is always a list, never null.
package panelapitest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// NoNulls fails the test for every JSON null in body whose path is not in
// nullable. Paths use dots for object keys and "[]" for any array element
// ("items[].end_at"); list nullable only the fields the TypeScript type marks
// as nullable.
func NoNulls(t testing.TB, what string, body []byte, nullable ...string) {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s: not JSON: %v", what, err)
	}
	allowed := make(map[string]bool, len(nullable))
	for _, p := range nullable {
		allowed[p] = true
	}
	var bad []string
	collectNulls(v, "", allowed, &bad)
	if len(bad) > 0 {
		sort.Strings(bad)
		t.Errorf("%s sends null where the panel expects a value or a list: %s", what, strings.Join(dedupe(bad), ", "))
	}
}

func collectNulls(v any, path string, allowed map[string]bool, bad *[]string) {
	switch x := v.(type) {
	case nil:
		if !allowed[path] {
			*bad = append(*bad, path)
		}
	case map[string]any:
		for k, e := range x {
			collectNulls(e, join(path, k), allowed, bad)
		}
	case []any:
		for _, e := range x {
			collectNulls(e, path+"[]", allowed, bad)
		}
	}
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func dedupe(s []string) []string {
	out := s[:0]
	for i, p := range s {
		if i == 0 || p != s[i-1] {
			out = append(out, p)
		}
	}
	return out
}

// Get serves GET path through h, signed by sign, and returns the body of the
// 2xx answer; any other answer fails the test.
func Get(t testing.TB, h http.Handler, sign func(*http.Request), path string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	sign(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code/100 != 2 {
		t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
	}
	return rec.Body.Bytes()
}

// EveryGet walks the answers of each path with NoNulls. nullable names the
// fields the TypeScript types mark as nullable, per path; it may be nil.
func EveryGet(t testing.TB, stage string, h http.Handler, sign func(*http.Request), paths []string, nullable map[string][]string) {
	t.Helper()
	for _, p := range paths {
		NoNulls(t, stage+" GET "+p, Get(t, h, sign, p), nullable[p]...)
	}
}
