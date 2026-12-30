// Package shape reads the marks the model puts after an answer and keeps the
// visible part short: what is shown, what waits behind a button, and what the
// model says about keeping it. No mark is ever left in what a person reads.
package shape

import (
	"encoding/json"
	"strings"
)

// Keep is what the model says about an answer everybody may be given.
type Keep struct {
	// Minutes is how long it holds by the model's word; code bounds it.
	Minutes  int      `json:"minutes"`
	Kind     string   `json:"kind"`
	Topic    string   `json:"topic"`
	Keywords []string `json:"keywords"`
	// Next are follow-up questions likely to come.
	Next []string `json:"next"`
	// Known is false for "not known yet".
	Known *bool `json:"known"`
}

// Answer is a model's text taken apart.
type Answer struct {
	Text, More string
	// Keep is nil when the model gave none, or a broken one.
	Keep *Keep
}

const (
	keepMark = ":::keep"
	moreMark = ":::more"
)

// Split takes the marks out of a text. It never fails: what cannot be read is
// dropped.
func Split(text string) Answer {
	var a Answer
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text, a.Keep = takeKeep(text)
	visible, more := takeMore(text)
	a.Text, a.More = clean(visible), clean(more)
	if a.Text == "" {
		a.Text, a.More = a.More, ""
	}
	return a
}

// takeKeep removes every keep line with its object, wherever it stands.
func takeKeep(text string) (string, *Keep) {
	var keep *Keep
	for {
		at := strings.Index(text, keepMark)
		if at < 0 {
			return text, keep
		}
		rest := text[at+len(keepMark):]
		object, after := jsonObject(rest)
		var k Keep
		if object != "" && json.Unmarshal([]byte(object), &k) == nil {
			keep = &k
		}
		text = strings.TrimRight(text[:at], " \t`") + after
	}
}

// jsonObject is the braces that open s, and what follows them. A broken or
// half-written one takes the rest of its line, or all of it when it never
// closes.
func jsonObject(s string) (object, after string) {
	start := strings.IndexByte(s, '{')
	if start < 0 || strings.TrimSpace(s[:start]) != "" {
		_, after, _ = strings.Cut(s, "\n")
		return "", line(after)
	}
	depth, quoted, escaped := 0, false, false
	for i := start; i < len(s); i++ {
		switch c := s[i]; {
		case escaped:
			escaped = false
		case c == '\\':
			escaped = quoted
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{':
			depth++
		case c == '}':
			if depth--; depth == 0 {
				return s[start : i+1], s[i+1:]
			}
		}
	}
	return "", ""
}

func line(rest string) string {
	if rest == "" {
		return ""
	}
	return "\n" + rest
}

// takeMore cuts the text at the first more mark outside code. What follows the
// mark, up to a closing ":::", is the part behind the button.
func takeMore(text string) (visible, more string) {
	var shown, hidden []string
	code, in := false, false
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			code = !code
		}
		if at := strings.Index(l, moreMark); at >= 0 && !code {
			before, after := l[:at], strings.TrimSpace(l[at+len(moreMark):])
			if strings.TrimSpace(before) != "" {
				shown = append(shown, before)
			}
			in = true
			if after != "" {
				hidden = append(hidden, after)
			}
			continue
		}
		switch {
		case in && !code && t == ":::" && !openFold(hidden):
			in = false
		case in:
			hidden = append(hidden, l)
		default:
			shown = append(shown, l)
		}
	}
	return strings.Join(shown, "\n"), strings.Join(hidden, "\n")
}

func openFold(lines []string) bool {
	open := 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, ":::fold") {
			open++
		} else if t == ":::" && open > 0 {
			open--
		}
	}
	return open > 0
}

// clean drops whatever is left of a mark: a half-written one at the end, or one
// nobody knows. The marks of a fold stay for the parser.
func clean(text string) string {
	lines := strings.Split(text, "\n")
	out := lines[:0]
	code := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			code = !code
		}
		if !code && strings.Contains(l, ":::") && t != ":::" && !strings.HasPrefix(t, ":::fold") {
			before, _, _ := strings.Cut(l, ":::")
			l = strings.TrimRight(before, " \t")
			if l == "" {
				continue
			}
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.TrimRight(strings.Join(out, "\n"), ": \n"))
}
