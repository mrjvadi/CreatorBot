package gwkit

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Obj is a JSON object with its numbers kept as written. A nil Obj is empty.
type Obj map[string]any

// parse is the object raw holds, or nil for anything else.
func parse(raw []byte) Obj {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var o Obj
	if d.Decode(&o) != nil {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return o
}

// Parse reads a webhook's body; nil when it is not one JSON object.
func Parse(raw []byte) Obj { return parse(raw) }

// Str is a text value, "" for anything else.
func (o Obj) Str(k string) string {
	s, _ := o[k].(string)
	return s
}

// Text is a text or a number as text.
func (o Obj) Text(k string) string {
	if n, ok := o[k].(json.Number); ok {
		return n.String()
	}
	return o.Str(k)
}

var whole = regexp.MustCompile(`^-?\d{1,15}(\.0+)?$`)

// Int reads a whole number, written as a number or as digits.
func (o Obj) Int(k string) (int64, bool) {
	s := o.Text(k)
	if !whole.MatchString(s) {
		return 0, false
	}
	s, _, _ = strings.Cut(s, ".")
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// Code is Int for a result code: ok is false when there is none.
func (o Obj) Code(k string) (int, bool) {
	n, ok := o.Int(k)
	if !ok || n > 1<<30 || n < -(1<<30) {
		return 0, false
	}
	return int(n), true
}

// Bool is a JSON boolean; anything else is false.
func (o Obj) Bool(k string) bool {
	b, _ := o[k].(bool)
	return b
}

// Obj is a nested object.
func (o Obj) Obj(k string) Obj {
	m, _ := o[k].(map[string]any)
	return m
}

// Message is what the provider said went wrong, under the usual names.
func (o Obj) Message() string {
	for _, m := range []Obj{o, o.Obj("errors"), o.Obj("error"), o.Obj("metaData")} {
		for _, k := range []string{"message", "error", "detail", "title"} {
			if s := m.Str(k); s != "" {
				return s
			}
		}
	}
	return ""
}

// ID is s when it matches re, else "".
func ID(s string, re *regexp.Regexp) string {
	if re.MatchString(s) {
		return s
	}
	return ""
}
