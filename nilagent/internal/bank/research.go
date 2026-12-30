package bank

import (
	"context"
	"errors"

	"github.com/mrjvadi/nilagent/internal/search"
	"github.com/mrjvadi/nilagent/internal/webpage"
)

// Web is the research done with the service's own search and reader.
type Web struct {
	Search interface {
		Search(ctx context.Context, query string, news bool, n int) ([]search.Result, error)
	}
	Read interface {
		Read(ctx context.Context, url string) (webpage.Page, error)
	}
}

const maxPages = 3

// Pages reads up to four pages of different publishers, news first.
func (w Web) Pages(ctx context.Context, question string) ([]Page, error) {
	if w.Search == nil || w.Read == nil {
		return nil, errors.New("bank: no search")
	}
	var out []Page
	seen := map[string]bool{}
	var failed error
	for _, news := range []bool{true, false} {
		hits, err := w.Search.Search(ctx, clip(question, 290), news, 8)
		if err != nil {
			failed = err
			continue
		}
		for _, h := range hits {
			who := publisher(h.URL)
			if len(out) >= maxPages || seen[who] {
				continue
			}
			seen[who] = true
			page, err := w.Read.Read(ctx, h.URL)
			if err != nil || page.Text == "" {
				continue
			}
			out = append(out, Page{URL: page.URL, Title: page.Title, Text: page.Text})
		}
	}
	if len(out) == 0 && failed != nil {
		return nil, failed
	}
	return out, nil
}
