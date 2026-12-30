package tools

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/baseprog"
)

// NewsSource is the data hub's news.
type NewsSource interface {
	News(ctx context.Context, query, lang string, n int) ([]baseprog.Article, error)
}

const newsCount = 6

func newsTools() []tool {
	return []tool{
		{define("news_latest", "The latest news, about a topic when one is given. Give each item in one line with its publisher and time.",
			`{"type":"object","properties":{"query":{"type":"string","description":"the topic; empty for headlines"}}}`),
			func(s *Session) bool {
				return s.who.Features.News && (s.box.News != nil || s.box.Search != nil && s.who.Features.WebSearch)
			},
			(*Session).newsLatest},
	}
}

func (s *Session) newsLatest(ctx context.Context, a args) (string, error) {
	topic := strings.TrimSpace(a.Query)
	if utf8.RuneCountInString(topic) > 100 {
		return "", errText("a topic has at most 100 characters")
	}
	var b strings.Builder
	if s.box.News != nil {
		// A hub that is down is not the end: the web is searched instead.
		got, err := s.box.News.News(ctx, topic, s.who.Lang, newsCount)
		if err != nil && (s.box.Search == nil || !s.who.Features.WebSearch) {
			return "", errText("the news service is not answering")
		}
		for _, n := range got {
			when := ""
			if !n.At.IsZero() {
				when = n.At.In(s.box.Zone).Format("2006-01-02 15:04")
			}
			fmt.Fprintf(&b, "- %s | %s | %s\n  %s\n  %s\n", clip(n.Title, 200), clip(n.Publisher, 60), when, n.URL, clip(n.Summary, 120))
			s.see(n.URL)
			s.mu.Lock()
			s.found = append(s.found, Source{Title: clip(n.Title, 120), URL: n.URL})
			s.mu.Unlock()
		}
	}
	if b.Len() == 0 {
		if s.box.Search == nil || !s.who.Features.WebSearch {
			return "no news found", nil
		}
		if topic == "" {
			topic = "news"
		}
		return s.webSearch(ctx, args{Query: topic, News: true})
	}
	return s.untrusted("news", b.String()), nil
}
