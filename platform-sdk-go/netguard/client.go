package netguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MaxRedirects is how many redirects one fetch follows.
const MaxRedirects = 5

var (
	// ErrType is a content type the caller did not ask for.
	ErrType = errors.New("netguard: that kind of content cannot be read")
	// ErrStatus is an answer that is not a success.
	ErrStatus = errors.New("netguard: the page refused")
)

// CheckURL accepts http and https without user info.
func CheckURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return ErrForbidden
	}
	return nil
}

// Transport is a transport that only connects through the guard and ignores
// any proxy of the environment.
func (g *Guard) Transport() *http.Transport {
	return &http.Transport{
		Proxy: nil, DialContext: g.DialContext, ForceAttemptHTTP2: true,
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns: 8, IdleConnTimeout: 30 * time.Second,
	}
}

// Client follows at most MaxRedirects redirects, checking each one.
func (g *Guard) Client(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout, Transport: g.Transport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > MaxRedirects {
				return fmt.Errorf("%w: too many redirects", ErrForbidden)
			}
			return CheckURL(req.URL)
		},
	}
}

// Page is a fetched body, at most the caller's limit long.
type Page struct {
	URL         string // after redirects
	ContentType string
	Body        []byte
}

// Fetcher reads web pages through a guard.
type Fetcher struct{ client *http.Client }

// NewFetcher builds a Fetcher whose every request ends after timeout.
func NewFetcher(g *Guard, timeout time.Duration) *Fetcher {
	return &Fetcher{client: g.Client(timeout)}
}

// Get reads raw, keeping at most max bytes. A content type that does not start
// with one of types is refused before the body is read.
func (f *Fetcher) Get(ctx context.Context, raw string, max int64, types ...string) (Page, error) {
	u, err := url.Parse(raw)
	if err != nil || CheckURL(u) != nil {
		return Page{}, ErrForbidden
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, ErrForbidden
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; NilAgent/1.0)")
	req.Header.Set("Accept-Language", "fa,en;q=0.8")
	res, err := f.client.Do(req)
	if err != nil {
		return Page{}, fmt.Errorf("netguard: fetch: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return Page{}, fmt.Errorf("%w (%d)", ErrStatus, res.StatusCode)
	}
	ct := strings.ToLower(res.Header.Get("Content-Type"))
	if !typeAllowed(ct, types) {
		return Page{}, ErrType
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, max))
	if err != nil {
		return Page{}, fmt.Errorf("netguard: read: %w", err)
	}
	return Page{URL: res.Request.URL.String(), ContentType: ct, Body: body}, nil
}

func typeAllowed(ct string, types []string) bool {
	for _, t := range types {
		if strings.HasPrefix(ct, t) {
			return true
		}
	}
	return len(types) == 0
}
