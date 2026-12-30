package tools

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/mrjvadi/nilagent/internal/baseprog"
)

type fakePrices struct{ down bool }

func (f *fakePrices) Toman(context.Context, string) (baseprog.Price, error) {
	if f.down {
		return baseprog.Price{}, baseprog.ErrDown
	}
	return baseprog.Price{Value: 99_000}, nil
}

func offered(s *Session) []string {
	var out []string
	for _, d := range s.Defs() {
		out = append(out, d.Name)
	}
	return out
}

func priced(src *fakePrices, question string) *Session {
	b, _, _ := box()
	if src != nil {
		b.Prices = src
	}
	a := asker(allOn())
	a.Question = question
	return b.Session(a)
}

func TestAPriceQuestionGetsOnlyThePriceToolUntilItAnswers(t *testing.T) {
	ctx := context.Background()
	src := &fakePrices{down: true}
	for name, s := range map[string]*Session{"down": priced(src, "قیمت دلار؟"), "unconnected": priced(nil, "دلار چنده")} {
		if got := offered(s); !slices.Equal(got, []string{"market_price"}) {
			t.Error(name, got)
		}
		s.Call(ctx, "market_price", `{"items":["dollar"]}`)
		if got := offered(s); !slices.Equal(got, []string{"market_price"}) {
			t.Error(name, "opened the web for a guess:", got)
		}
		if got := s.Call(ctx, "web_search", `{"query":"dollar"}`); !strings.HasPrefix(got, "error:") {
			t.Error(name, got)
		}
	}
	src.down = false
	s := priced(src, "قیمت دلار؟")
	if got := s.Call(ctx, "market_price", `{}`); !strings.Contains(got, "99,000 toman") || !slices.Contains(offered(s), "more_tools") {
		t.Error(got, offered(s))
	}
	if got := offered(priced(src, "what is a dollar?")); !slices.Contains(got, "web_search") {
		t.Error("not a price question:", got)
	}
}

func TestOfficialDollarRatesOnAPageAreMarkedBeforeTheModelReads(t *testing.T) {
	s := priced(&fakePrices{}, "news")
	got := s.marked(context.Background(), "قیمت دلار 42000 تومان\nدلار 98,000 تومان")
	if !strings.Contains(strings.Split(got, "\n")[0], "official or old") || strings.Contains(strings.Split(got, "\n")[1], "official or") {
		t.Error(got)
	}
}

func TestAnAddressWithAQueryTheModelWroteIsRefusedAndAnswersKeepOnlyKnownLinks(t *testing.T) {
	b, web, _ := box()
	s := b.Session(asker(allOn()))
	s.BeginStep()
	if got := s.Call(context.Background(), "open_page", `{"url":"https://fine.test/x?q=words"}`); !strings.HasPrefix(got, "error:") || len(web.opened) != 0 {
		t.Error(got)
	}
	got := s.Links("see example.com/page, not https://made.test/?d=1 or evil.test/path. node.js and python.org stay")
	if got != "see example.com/page, not […] or […]. node.js and python.org stay" {
		t.Error(got)
	}
}
