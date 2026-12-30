package certstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
)

// Client is certmagic.Storage over a Server.
type Client struct {
	base string
	http *http.Client
	// retry is how often a held lock is asked for again, renew how often a
	// held one is extended.
	retry, renew time.Duration

	mu    sync.Mutex
	locks map[string]held
}

type held struct {
	owner string
	stop  context.CancelFunc
}

var _ certmagic.Storage = (*Client)(nil)

// NewClient talks to the storage server at base (http://host:port) with hc.
func NewClient(base string, hc *http.Client) *Client {
	return &Client{base: base, http: hc, retry: 500 * time.Millisecond, renew: leaseFor / 3, locks: map[string]held{}}
}

// call does one request. A missing key is fs.ErrNotExist, as certmagic expects.
func (c *Client) call(ctx context.Context, method, what string, q url.Values, body []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+prefix+what+"?"+q.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("certstore: the main server does not answer: %w", err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, maxValue+1))
	switch {
	case err != nil:
		return nil, res.StatusCode, err
	case res.StatusCode == http.StatusNotFound:
		return nil, res.StatusCode, fs.ErrNotExist
	case res.StatusCode >= 300 && res.StatusCode != http.StatusConflict:
		return nil, res.StatusCode, fmt.Errorf("certstore: %s answered %d", what, res.StatusCode)
	}
	return out, res.StatusCode, nil
}

func byKey(key string) url.Values { return url.Values{"key": {key}} }

// Load implements certmagic.Storage.
func (c *Client) Load(ctx context.Context, key string) ([]byte, error) {
	v, _, err := c.call(ctx, http.MethodGet, "value", byKey(key), nil)
	return v, err
}

// Store implements certmagic.Storage.
func (c *Client) Store(ctx context.Context, key string, value []byte) error {
	_, _, err := c.call(ctx, http.MethodPut, "value", byKey(key), value)
	return err
}

// Delete implements certmagic.Storage.
func (c *Client) Delete(ctx context.Context, key string) error {
	_, _, err := c.call(ctx, http.MethodDelete, "value", byKey(key), nil)
	return err
}

// Exists implements certmagic.Storage.
func (c *Client) Exists(ctx context.Context, key string) bool {
	_, err := c.Stat(ctx, key)
	return err == nil
}

// Stat implements certmagic.Storage.
func (c *Client) Stat(ctx context.Context, key string) (certmagic.KeyInfo, error) {
	var info certmagic.KeyInfo
	v, _, err := c.call(ctx, http.MethodGet, "stat", byKey(key), nil)
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(v, &info)
	return info, err
}

// List implements certmagic.Storage.
func (c *Client) List(ctx context.Context, key string, recursive bool) ([]string, error) {
	q := byKey(key)
	if recursive {
		q.Set("recursive", "1")
	}
	v, _, err := c.call(ctx, http.MethodGet, "list", q, nil)
	if err != nil {
		return nil, err
	}
	var keys []string
	err = json.Unmarshal(v, &keys)
	return keys, err
}

// Lock implements certmagic.Locker: it waits for the lease and keeps renewing
// it until Unlock.
func (c *Client) Lock(ctx context.Context, name string) error {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	q := url.Values{"name": {name}, "owner": {fmt.Sprintf("%x", id)}}
	for {
		_, code, err := c.call(ctx, http.MethodPost, "lock", q, nil)
		if err != nil {
			return err
		}
		if code != http.StatusConflict {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.retry):
		}
	}
	keep, stop := context.WithCancel(context.WithoutCancel(ctx))
	c.mu.Lock()
	c.locks[name] = held{owner: q.Get("owner"), stop: stop}
	c.mu.Unlock()
	go c.keepLease(keep, q)
	return nil
}

func (c *Client) keepLease(ctx context.Context, q url.Values) {
	t := time.NewTicker(c.renew)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			// A failed renewal is left to the next tick; the lease outlives two.
			_, _, _ = c.call(ctx, http.MethodPost, "lock", q, nil)
		}
	}
}

// Unlock implements certmagic.Locker.
func (c *Client) Unlock(ctx context.Context, name string) error {
	c.mu.Lock()
	l, ok := c.locks[name]
	delete(c.locks, name)
	c.mu.Unlock()
	if !ok {
		return nil
	}
	l.stop()
	_, _, err := c.call(ctx, http.MethodDelete, "lock", url.Values{"name": {name}, "owner": {l.owner}}, nil)
	return err
}

// String names the storage in certmagic's messages.
func (c *Client) String() string { return "certstore on the main server" }
