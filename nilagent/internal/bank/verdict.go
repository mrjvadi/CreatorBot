package bank

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// Page is a page that was read.
type Page struct {
	URL, Title, Text, Date string
}

// reading is what the model made of the pages, before code checks it.
type reading struct {
	Kind          string `json:"kind"`
	Subject       string `json:"subject"`
	Question      string `json:"question"`
	Answer        string `json:"answer"`
	Verdict       string `json:"verdict"`
	CorrectText   string `json:"correct_text"`
	Breaking      bool   `json:"breaking"`
	PrivatePerson bool   `json:"private_person"`
	Evidence      []struct {
		Source int    `json:"source"`
		Quote  string `json:"quote"`
	} `json:"evidence"`
}

var errGarbled = errors.New("bank: the model did not answer in the asked form")

// decode reads the JSON object in a model's answer.
func decode(text string, out any) error {
	from, to := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if from < 0 || to < from {
		return errGarbled
	}
	if err := json.Unmarshal([]byte(text[from:to+1]), out); err != nil {
		return errGarbled
	}
	return nil
}

const (
	minQuote  = 20
	maxAnswer = 1500
)

// quoted keeps the evidence whose sentence really is in the page it names, one
// per publisher and not the same agency text twice.
func quoted(r reading, pages []Page) []Source {
	var out []Source
	for _, e := range r.Evidence {
		if e.Source < 1 || e.Source > len(pages) || utf8.RuneCountInString(e.Quote) < minQuote {
			continue
		}
		p, q := pages[e.Source-1], Key(e.Quote)
		if q == "" || !strings.Contains(Key(p.Title+" "+p.Text), q) {
			continue
		}
		s := Source{URL: p.URL, Title: clip(p.Title, 120), Publisher: publisher(p.URL), Date: p.Date, Quote: clip(e.Quote, 300)}
		if !slices.ContainsFunc(out, func(o Source) bool { return o.Publisher == s.Publisher || Key(o.Quote) == q }) {
			out = append(out, s)
		}
	}
	return out
}

// publisher is the site of an address, without "www.".
func publisher(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func official(sources []Source) bool {
	return slices.ContainsFunc(sources, func(s Source) bool {
		return slices.ContainsFunc(data().OfficialSuffix, func(suffix string) bool {
			return strings.HasSuffix(s.Publisher, suffix) || s.Publisher == strings.TrimPrefix(suffix, ".")
		})
	})
}

// judged is the verdict the evidence allows: saying something is true or false
// takes two publishers or an official one.
func judged(verdict string, sources []Source) string {
	if !slices.Contains(Verdicts(), verdict) {
		return Unproven
	}
	switch verdict {
	case True, False, Partly:
		if len(sources) < 2 && !official(sources) {
			return Unproven
		}
	case NotYet:
		if len(sources) == 0 {
			return Unproven
		}
	}
	return verdict
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
