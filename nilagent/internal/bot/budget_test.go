package bot

import (
	"encoding/json"
	"strings"
	"testing"
)

// tokens estimates what a text costs: about four Latin characters or two of
// another script to a token.
func tokens(s string) int {
	latin, other := 0, 0
	for _, r := range s {
		if r < 128 {
			latin++
		} else {
			other++
		}
	}
	return latin/4 + other/2
}

type sent struct{ total, system, tools, history, results, offered int }

// weigh splits one request the model got into what it is made of.
func weigh(t *testing.T, body string) sent {
	var r struct {
		Messages []struct{ Role, Content string }
		Tools    []json.RawMessage
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatal(err)
	}
	s := sent{offered: len(r.Tools)}
	for i, m := range r.Messages {
		switch {
		case m.Role == "system":
			s.system += tokens(m.Content)
		case m.Role == "tool":
			s.results += tokens(m.Content)
		case i < len(r.Messages)-1:
			s.history += tokens(m.Content)
		}
	}
	for _, tool := range r.Tools {
		s.tools += tokens(string(tool))
	}
	s.total = tokens(body)
	return s
}

// The estimated tokens one step may send, by kind of message, so that the
// prompt and the tools do not grow back. Before 2026-12-25 a greeting sent
// 2500 here, and about 9000 in use.
func TestOneStepStaysWithinItsBudget(t *testing.T) {
	long := strings.Repeat("یک جواب قبلی. ", 400)
	search := []reply{{tool: "web_search", args: `{"query":"space"}`}, {text: "x"}}
	for _, c := range []struct {
		kind, before, text string
		replies            []reply
		total, tools       int
	}{
		{"greeting", "", "سلام", nil, 1400, 200},
		{"knowledge", "", "فتوسنتز چیه؟", nil, 1400, 200},
		{"search", "", "درباره مأموریت‌های فضایی تازه در وب بگرد", search, 1600, 250},
		{"price", "", "قیمت دلار چنده", nil, 1400, 0},
		// A long talk before: only so much of it goes along.
		{"long talk", long, "و بعدش؟", nil, 2300, 200},
	} {
		w := newWorld(t)
		w.model.script(reply{text: c.before + "باشه."})
		w.write(owner, "یک سؤال قبلی درباره‌ی سفر")
		w.model.script(c.replies...)
		w.write(owner, c.text)
		for i, body := range w.model.asked() {
			s := weigh(t, body)
			t.Logf("%-9s step %d: total %d, system %d, tools %d (%d), history %d, results %d", c.kind, i+1, s.total, s.system, s.tools,
				s.offered, s.history, s.results)
			if s.total > c.total || s.tools > c.tools {
				t.Errorf("%s step %d is over its budget: %+v", c.kind, i+1, s)
			}
		}
	}
}
