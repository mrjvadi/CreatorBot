// Package search asks the platform's own SearXNG.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrSearch is a search service that did not answer usably. It carries no text
// of the service.
var ErrSearch = errors.New("search: the search service did not answer")

// Result is one hit.
type Result struct {
	Title   string
	URL     string
	Snippet string
}

// Client talks to SearXNG. The address is configuration, not user input, so it
// is not reached through the guard.
type Client struct {
	base string
	http *http.Client
}

// New builds a Client for the instance at base.
func New(base string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 20 * time.Second}}
}

type langKey struct{}

// WithLang names the asker's language ("fa" or "en") for the searches of ctx,
// so that results are of their language and, for Persian, of Iran.
func WithLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

// Search returns at most n results. news asks the news sources.
func (c *Client) Search(ctx context.Context, query string, news bool, n int) ([]Result, error) {
	q := url.Values{"q": {query}, "format": {"json"}, "categories": {"general"}}
	if news {
		q.Set("categories", "news")
	}
	switch lang, _ := ctx.Value(langKey{}).(string); lang {
	case "fa":
		q.Set("language", "fa-IR")
	case "en":
		q.Set("language", "en")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/search?"+q.Encode(), nil)
	if err != nil {
		return nil, ErrSearch
	}
	// SearXNG logs an error for every request that names no caller.
	req.Header.Set("X-Real-IP", "127.0.0.1")
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSearch, ctxOr(ctx, errors.New("unreachable")))
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w (%d)", ErrSearch, res.StatusCode)
	}
	var body struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&body); err != nil {
		return nil, ErrSearch
	}
	out := []Result{}
	for _, r := range body.Results {
		if len(out) == n || !strings.HasPrefix(r.URL, "http") {
			continue
		}
		out = append(out, Result{Title: r.Title, URL: r.URL, Snippet: r.Content})
	}
	return out, nil
}

func ctxOr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
