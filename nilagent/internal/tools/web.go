package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/search"
	"github.com/mrjvadi/platform-sdk-go/netguard"
)

const (
	maxPageRunes = 3500
	// A page with fewer words than this without JavaScript is rendered.
	emptyPage  = 200
	maxResults = 5
	// maxListRunes bounds a list the data hub answers with.
	maxListRunes = 1800
)

const urlParams = `{"type":"object","properties":{"url":{"type":"string"}},"required":["url"]}`

// pageParams also takes the number of a search result, so that no address has
// to go to the model and back.
const pageParams = `{"type":"object","properties":{"url":{"type":"string","description":"a result number or an address"}},"required":["url"]}`

func webTools() []tool {
	return []tool{
		{define("web_search", "Search the web. Put place, country and date in the query. news=true for current events.",
			`{"type":"object","properties":{"query":{"type":"string"},"news":{"type":"boolean"}},"required":["query"]}`),
			func(s *Session) bool { return s.who.Features.WebSearch && s.box.Search != nil },
			(*Session).webSearch},
		{define("open_page", "Read the text of a web page.", pageParams),
			func(s *Session) bool { return s.who.Features.OpenPage && s.box.Pages != nil },
			(*Session).openPage},
		{define("screenshot", "Take a picture of a web page; it is sent to the user with your answer.", urlParams),
			func(s *Session) bool { return s.who.Features.Screenshot && s.box.Browser != nil },
			(*Session).screenshot},
	}
}

func (s *Session) webSearch(ctx context.Context, a args) (string, error) {
	if q := strings.TrimSpace(a.Query); q == "" || utf8.RuneCountInString(q) > 300 {
		return "", errText("query must have 1 to 300 characters")
	}
	got, err := s.box.Search.Search(search.WithLang(ctx, s.who.Lang), a.Query, a.News, maxResults)
	if err != nil {
		return "", err
	}
	if len(got) == 0 {
		return "no results", nil
	}
	s.lookFor(a.Query)
	var b strings.Builder
	for _, r := range got {
		n := s.number(Source{Title: clip(r.Title, 120), URL: r.URL})
		fmt.Fprintf(&b, "%d. %s (%s)\n%s\n", n, clip(r.Title, 90), publisherOf(r.URL), clip(r.Snippet, 130))
	}
	return s.untrusted("web search", s.marked(ctx, b.String())), nil
}

func (s *Session) openPage(ctx context.Context, a args) (string, error) {
	url, err := s.address(s.numbered(a.URL))
	if err != nil {
		return "", err
	}
	page, err := s.box.Pages.Read(ctx, url)
	if err != nil && !renderable(err) {
		return "", err
	}
	if utf8.RuneCountInString(page.Text) < emptyPage && s.box.Browser != nil {
		if rendered, rerr := s.box.Browser.Render(ctx, url); rerr == nil && len(rendered.Text) > len(page.Text) {
			page, err = rendered, nil
		}
	}
	if err != nil {
		return "", err
	}
	s.read(page.Title, page.URL)
	s.see(page.Text)
	if page.Text != "" {
		s.mu.Lock()
		s.pages = append(s.pages, bank.Page{URL: page.URL, Title: page.Title, Text: page.Text})
		s.mu.Unlock()
	}
	if page.Text == "" {
		return "the page has no readable text", nil
	}
	return s.untrusted("page of "+publisherOf(page.URL), s.marked(ctx, s.excerptOf(page.Title, page.Text))), nil
}

// lookFor adds what was searched to what pages are read for.
func (s *Session) lookFor(query string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.looking += " " + query
}

// excerptOf is what of a page reaches the model.
func (s *Session) excerptOf(title, text string) string {
	s.mu.Lock()
	looking, n := s.who.Question+" "+s.looking, pageBudget(s.excerpts)
	s.excerpts++
	s.mu.Unlock()
	return clip(title, 120) + "\n" + excerpt(text, looking, n)
}

// number keeps a search result and gives the number it is opened by.
func (s *Session) number(found Source) int {
	s.see(found.URL)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.found = append(s.found, found)
	return len(s.found)
}

// numbered is the address of a result's number, else what was given.
func (s *Session) numbered(ref string) string {
	n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(ref), "#[]."))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || n < 1 || n > len(s.found) {
		return ref
	}
	return s.found[n-1].URL
}

// Offer lists pages already known, for a run that starts from them.
func (s *Session) Offer(list []Source) string {
	var b strings.Builder
	for _, src := range list {
		n := s.number(src)
		fmt.Fprintf(&b, "%d. %s (%s)\n", n, clip(src.Title, 120), publisherOf(src.URL))
	}
	return b.String()
}

// publisherOf is a page's site: who says it, without the address.
func publisherOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return "the web"
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

// renderable is a refusal a real browser may get past. A forbidden address or
// an unreadable type is not.
func renderable(err error) bool { return errors.Is(err, netguard.ErrStatus) }

// read records a page as used.
func (s *Session) read(title, url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.opened {
		if o.URL == url {
			return
		}
	}
	s.opened = append(s.opened, Source{Title: clip(title, 120), URL: url})
}

func (s *Session) screenshot(ctx context.Context, a args) (string, error) {
	url, err := s.address(a.URL)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	full := len(s.photos) >= 3
	s.mu.Unlock()
	if full {
		return "", errText("at most 3 screenshots in one answer")
	}
	shot, err := s.box.Browser.Screenshot(ctx, url)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.photos = append(s.photos, shot)
	s.tainted = true
	s.mu.Unlock()
	s.read("", url)
	return "the screenshot was taken and will be sent to the user; you cannot see it", nil
}

// describe is a failure in words that name no host of ours.
func describe(err error) string {
	switch {
	case errors.Is(err, netguard.ErrForbidden):
		return "that address is not allowed"
	case errors.Is(err, netguard.ErrResolve):
		return "the site's name did not resolve"
	case errors.Is(err, netguard.ErrType):
		return "that kind of content cannot be read"
	case errors.Is(err, netguard.ErrStatus):
		return "the site refused the request"
	case errors.Is(err, search.ErrSearch):
		return "the search service is not answering"
	case errors.Is(err, context.DeadlineExceeded):
		return "it took too long"
	}
	return "it did not work"
}
