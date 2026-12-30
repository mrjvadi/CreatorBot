package baseprog

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// maxCached bounds the answers kept.
const maxCached = 500

type kept struct {
	body  map[string]any
	until time.Time
}

// cache keeps the answers that are the same for everyone, so that the one key's
// limit of the hub goes further.
type cache struct {
	mu sync.Mutex
	m  map[string]kept
}

func newCache() *cache { return &cache{m: map[string]kept{}} }

func (c *cache) get(key string, now time.Time) (map[string]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, ok := c.m[key]
	return k.body, ok && now.Before(k.until)
}

func (c *cache) put(key string, body map[string]any, until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= maxCached {
		clear(c.m)
	}
	c.m[key] = kept{body, until}
}

// Lookup reads one endpoint of the hub. With a ttl the answer is kept that long,
// which is only for what does not depend on who asks.
func (c *Client) Lookup(ctx context.Context, path string, params url.Values, ttl time.Duration) (map[string]any, error) {
	if c == nil {
		return nil, ErrNotConfigured
	}
	key := path + "?" + params.Encode()
	if ttl > 0 {
		if body, ok := c.cache.get(key, time.Now()); ok {
			return body, nil
		}
	}
	var body map[string]any
	if err := c.get(ctx, path, params, &body); err != nil {
		return nil, err
	}
	if ttl > 0 {
		c.cache.put(key, body, time.Now().Add(ttl))
	}
	return body, nil
}

// Translate translates text into the language target and names the language it
// was in. The text goes in the body, never in the address, and is not kept.
func (c *Client) Translate(ctx context.Context, text, target string) (out, detected string, err error) {
	if c == nil {
		return "", "", ErrNotConfigured
	}
	raw, err := json.Marshal(map[string]string{"text": text, "source": "auto", "target": target})
	if err != nil {
		return "", "", ErrDown
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/translation/translate", bytes.NewReader(raw))
	if err != nil {
		return "", "", ErrDown
	}
	req.Header.Set("X-API-Key", c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", ErrDown
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Text     string `json:"translated_text"`
		Detected string `json:"detected_language"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body) != nil || body.Text == "" {
		return "", "", ErrDown
	}
	return body.Text, body.Detected, nil
}
