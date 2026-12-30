// Package baseprog reads the platform's data hub over HTTP. Its address is
// configured, like the model's, so it does not go through the web guard.
package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrNotConfigured is a service without an address or a key.
	ErrNotConfigured = errors.New("baseprog: not connected")
	// ErrDown is a service that did not give a usable answer. It carries no
	// address.
	ErrDown = errors.New("baseprog: not answering")
	// ErrMissing is a thing the hub does not have.
	ErrMissing = errors.New("baseprog: not found")
	// ErrUnit is a price whose unit cannot be trusted.
	ErrUnit = errors.New("baseprog: unknown price unit")
)

const maxBody = 1 << 20

// The hub writes its local time without a zone.
const stamp = "2006-01-02 15:04:05"

// Client talks to one baseProg.
type Client struct {
	base, key string
	http      *http.Client
	zone      *time.Location
	cache     *cache
}

// New returns nil when the address or the key is missing.
func New(base, key string, zone *time.Location) *Client {
	if base == "" || key == "" {
		return nil
	}
	return &Client{base: strings.TrimRight(base, "/"), key: key, zone: zone, cache: newCache(), http: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// String keeps the key out of anything that prints the client.
func (c *Client) String() string { return "baseprog" }

// GoString is String for %#v.
func (c *Client) GoString() string { return c.String() }

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	if c == nil {
		return ErrNotConfigured
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return ErrDown
	}
	req.Header.Set("X-API-Key", c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return ErrDown
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return ErrMissing
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w (status %d)", ErrDown, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return ErrDown
	}
	return nil
}

// Price is one symbol's price.
type Price struct {
	Value float64 // in toman
	// At is when the oldest of its Sources was updated, not when the price was.
	At      time.Time
	Sources int
}

// Toman is the price of a catalogue symbol in toman. The unit is taken from the
// answer: rial is divided by ten, and an unnamed or other unit is refused.
func (c *Client) Toman(ctx context.Context, symbol string) (Price, error) {
	var body struct {
		Price     float64 `json:"price"`
		Median    float64 `json:"median"`
		Sources   int     `json:"sample_size"`
		Currency  string  `json:"currency"`
		UpdatedAt string  `json:"updated_at"`
	}
	if err := c.get(ctx, "/v1/currency/symbol", url.Values{"symbol": {symbol}, "currency": {"IRT"}}, &body); err != nil {
		return Price{}, err
	}
	// The mean counts sources that stopped long ago; the middle of three or more
	// is not moved by one of them.
	if body.Sources >= 3 && body.Median > 0 {
		body.Price = body.Median
	}
	switch body.Currency {
	case "IRT":
	case "IRR":
		body.Price /= 10
	default:
		return Price{}, ErrUnit
	}
	if body.Price <= 0 {
		return Price{}, ErrDown
	}
	p := Price{Value: body.Price, Sources: body.Sources, At: c.when(body.UpdatedAt)}
	return p, nil
}

// Article is one news item of the hub.
type Article struct {
	Title, URL, Publisher, Summary string
	At                             time.Time
}

// News are the latest articles of lang ("fa", "en" or "" for any), about query
// when it is given.
func (c *Client) News(ctx context.Context, query, lang string, n int) ([]Article, error) {
	var body struct {
		Articles []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			Publisher string `json:"publisher"`
			Source    string `json:"source"`
			Summary   string `json:"summary"`
			Published string `json:"published_at"`
		} `json:"articles"`
	}
	path, q := "/v1/news/latest", url.Values{"limit": {strconv.Itoa(n)}}
	if query != "" {
		path = "/v1/news/search"
		q.Set("q", query)
	}
	if lang != "" {
		q.Set("language", lang)
	}
	if err := c.get(ctx, path, q, &body); err != nil {
		return nil, err
	}
	out := []Article{}
	for _, a := range body.Articles[:min(len(body.Articles), n)] {
		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || a.Title == "" {
			continue
		}
		item := Article{Title: a.Title, URL: a.URL, Publisher: a.Publisher, Summary: a.Summary}
		if item.Publisher == "" {
			item.Publisher = u.Hostname()
		}
		item.At = c.when(a.Published)
		out = append(out, item)
	}
	return out, nil
}

// when reads the hub's time; zero when it cannot be read.
func (c *Client) when(s string) time.Time {
	if at, err := time.ParseInLocation(stamp, s, c.zone); err == nil {
		return at
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return at
}
