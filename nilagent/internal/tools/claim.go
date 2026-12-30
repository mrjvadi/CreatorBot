package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/bank"
)

// Checker judges claims, from the bank or by reading publishers.
type Checker interface {
	Check(ctx context.Context, claim, lang string) (bank.Entry, bool, error)
}

func claimTools() []tool {
	return []tool{
		{define("check_claim", "Check whether a claim or rumour is true, against earlier checks and independent publishers.",
			`{"type":"object","properties":{"claim":{"type":"string","description":"the claim as one sentence"}},"required":["claim"]}`),
			func(s *Session) bool { return s.who.Features.ClaimCheck && s.box.Claims != nil },
			(*Session).checkClaim},
	}
}

func (s *Session) checkClaim(ctx context.Context, a args) (string, error) {
	claim := strings.TrimSpace(a.Query)
	if claim == "" {
		claim = strings.TrimSpace(a.Claim)
	}
	if n := utf8.RuneCountInString(claim); n < 8 || n > 400 {
		return "", errText("a claim has 8 to 400 characters")
	}
	s.mu.Lock()
	again := s.checked != nil
	s.mu.Unlock()
	if again {
		return "", errText("one claim is checked in one answer")
	}
	e, cached, err := s.box.Claims.Check(ctx, claim, s.who.Lang)
	if errors.Is(err, bank.ErrNoSources) {
		return "", errText("nothing could be read about it, so it cannot be checked now")
	}
	if err != nil {
		return "", errText("the check did not work")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "verdict: %s\n%s\n", e.Verdict, e.Answer)
	if e.CorrectText != "" {
		fmt.Fprintf(&b, "correct version: %s\n", e.CorrectText)
	}
	fmt.Fprintf(&b, "checked on: %s\n", e.CheckedAt.In(s.box.Zone).Format("2006-01-02"))
	for _, src := range e.Sources {
		fmt.Fprintf(&b, "source: %s %s %s\n", src.Publisher, src.Date, src.URL)
		s.see(src.URL)
		s.read(src.Title, src.URL)
	}
	if cached {
		b.WriteString("This was checked earlier; say when.\n")
	}
	s.mu.Lock()
	s.checked = &e
	s.mu.Unlock()
	return s.untrusted("the claim check", b.String()) + "\nGive the verdict first, then what is wrong and the correct version, with dates. Claim no more certainty than this.", nil
}

// Checked is the claim judged in this run, nil when none was.
func (s *Session) Checked() *bank.Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checked
}

// Pages are the pages the run read the text of.
func (s *Session) Pages() []bank.Page {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pages
}
