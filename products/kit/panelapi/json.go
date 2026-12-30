package panelapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// MaxBody is the largest request body a panel endpoint reads.
const MaxBody = 64 << 10

// Reply writes v as JSON with the status code.
func Reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Fail writes {"error": msg} with the status code.
func Fail(w http.ResponseWriter, code int, msg string) {
	Reply(w, code, map[string]string{"error": msg})
}

// Decode reads the request body into v, at most MaxBody bytes, refusing
// unknown fields. On failure it has already answered 400.
func Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, MaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		Fail(w, http.StatusBadRequest, "bad request body")
		return false
	}
	return true
}

// PathID reads the {id} path value as a non-zero integer. On failure it has
// already answered 400.
func PathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || n == 0 {
		Fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return n, true
}

// PositiveInt parses a positive integer from a query value.
func PositiveInt(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n, err == nil && n > 0
}

// List returns s, or an empty list when s is nil, so the JSON is [] and never
// null: the panels read every list field with .length and .map.
func List[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
