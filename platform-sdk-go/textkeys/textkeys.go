// Package textkeys fills "service keys" into texts a bot owner wrote.
//
// An owner puts {{currency.bitcoin}} or {{news.headlines}} into a welcome
// text; the bot asks the panel for the live values just before sending and
// substitutes them. The panel (paneld) is the only gateway to the services, so
// the bot needs nothing but its NATS connection.
//
// Rules a caller can rely on:
//
//   - Nothing here ever returns an error or takes longer than Timeout. A key
//     that cannot be fetched becomes "در دسترس نیست"; a key the panel does not
//     know is left exactly as typed; text without "{{" costs nothing.
//   - Only OWNER-written text goes in. Substitute first and insert end-user
//     values afterwards, never the other way round, so a user whose name is
//     "{{currency.bitcoin}}" triggers nothing.
//   - Values are plain text. When the result is sent as Telegram HTML pass an
//     escape function (html.EscapeString) so a value can never carry markup.
package textkeys

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Subject is the request/reply subject paneld answers on.
const Subject = panelv1.SubjKeysResolve

// Unavailable is what a key that exists but has no value right now becomes.
const Unavailable = "در دسترس نیست"

// Limits.
const (
	MaxKeysPerText = panelv1.MaxKeysPerRequest
	MaxKeyLen      = panelv1.MaxKeyLen
	MaxCacheKeys   = 500
	MaxValueRunes  = panelv1.MaxValueRunes

	Timeout     = 1500 * time.Millisecond
	TTL         = 60 * time.Second
	FailureTTL  = 15 * time.Second
	unknownTTL  = 60 * time.Second
	maxTextSize = 64 << 10 // longer texts are left alone
)

// Request is what paneld receives; Reply is what it answers (the contract's
// own types, so the wire shape cannot drift).
type (
	Request = panelv1.ResolveRequest
	Reply   = panelv1.ResolveReply
)

// Requester asks the panel for values. natsx is one implementation; tests use
// a fake.
type Requester interface {
	Resolve(ctx context.Context, keys []string) (Reply, error)
}

// RequesterFunc adapts a function.
type RequesterFunc func(ctx context.Context, keys []string) (Reply, error)

// Resolve calls f.
func (f RequesterFunc) Resolve(ctx context.Context, keys []string) (Reply, error) {
	return f(ctx, keys)
}

// NATS asks over the platform bus, the way every product reaches a service.
func NATS(conn *natsx.Conn) Requester {
	return RequesterFunc(func(ctx context.Context, keys []string) (Reply, error) {
		return natsx.Request[Request, Reply](ctx, conn, Subject, Request{Keys: keys})
	})
}

// placeholder: {{service.name}} or {{service.name.arg}}, or the legacy
// single-word {{btc_usd}}. Lowercase [a-z0-9_-] parts only.
var placeholder = regexp.MustCompile(`\{\{([a-z0-9_-]{1,32}(?:\.[a-z0-9_-]{1,32}){0,2})\}\}`)

type state int

const (
	stOK state = iota
	stUnavailable
	stUnknown
)

type entry struct {
	val     string
	st      state
	expires time.Time
}

type call struct{ done chan struct{} }

// Client renders texts. The zero value is not usable; use New. A nil *Client
// is valid and leaves every text untouched, so a bot without a bus needs no
// special case.
type Client struct {
	req Requester
	now func() time.Time

	mu       sync.Mutex
	cache    map[string]entry
	inflight map[string]*call
}

// New returns a Client over req (nil req gives a client that changes nothing).
func New(req Requester) *Client {
	if req == nil {
		return nil
	}
	return &Client{req: req, now: time.Now, cache: map[string]entry{}, inflight: map[string]*call{}}
}

// Has reports whether text contains anything that looks like a key.
func Has(text string) bool {
	return strings.Contains(text, "{{") && placeholder.MatchString(text)
}

// Render substitutes the keys in text with plain values.
func (c *Client) Render(ctx context.Context, text string) string {
	return c.render(ctx, text, nil, nil)
}

// RenderEscaped is Render for text that is sent as HTML: escape is applied to
// each inserted value (not to the rest of the text, which the owner wrote as
// markup on purpose).
func (c *Client) RenderEscaped(ctx context.Context, text string, escape func(string) string) string {
	return c.render(ctx, text, nil, escape)
}

// RenderAll is for plain owner text that is itself sent as HTML: escape is
// applied to the literal parts and to the values alike.
func (c *Client) RenderAll(ctx context.Context, text string, escape func(string) string) string {
	return c.render(ctx, text, escape, escape)
}

func (c *Client) render(ctx context.Context, text string, escLit, escVal func(string) string) string {
	fallback := func() string {
		if escLit != nil {
			return escLit(text)
		}
		return text
	}
	if c == nil || len(text) > maxTextSize || !strings.Contains(text, "{{") {
		return fallback()
	}
	locs := placeholder.FindAllStringSubmatchIndex(text, -1)
	if len(locs) == 0 {
		return fallback()
	}

	// The first MaxKeysPerText distinct keys are served; later ones stay as typed.
	var keys []string
	seen := map[string]bool{}
	for _, l := range locs {
		k := text[l[2]:l[3]]
		if seen[k] || len(k) > MaxKeyLen {
			continue
		}
		if len(keys) < MaxKeysPerText {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	res := c.lookup(ctx, keys)

	var b strings.Builder
	last := 0
	lit := func(s string) {
		if escLit != nil {
			s = escLit(s)
		}
		b.WriteString(s)
	}
	for _, l := range locs {
		k := text[l[2]:l[3]]
		e, ok := res[k]
		if !ok || e.st == stUnknown {
			continue // stays as typed (part of the next literal run)
		}
		lit(text[last:l[0]])
		v := e.val
		if e.st == stUnavailable {
			v = Unavailable
		}
		if escVal != nil {
			v = escVal(v)
		}
		b.WriteString(v)
		last = l[1]
	}
	lit(text[last:])
	return b.String()
}

// lookup returns an entry for every key it could decide about; keys missing
// from the result are not served (over the limit).
func (c *Client) lookup(ctx context.Context, keys []string) map[string]entry {
	out := make(map[string]entry, len(keys))
	var mine []string
	waits := map[string]*call{}

	now := c.now()
	c.mu.Lock()
	for _, k := range keys {
		if e, ok := c.cache[k]; ok && now.Before(e.expires) {
			out[k] = e
			continue
		}
		if cl, ok := c.inflight[k]; ok {
			waits[k] = cl
			continue
		}
		c.inflight[k] = &call{done: make(chan struct{})}
		mine = append(mine, k)
	}
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	if len(mine) > 0 {
		c.fetch(ctx, mine)
	}
	for k, cl := range waits {
		select {
		case <-cl.done:
		case <-ctx.Done():
		}
		_ = k
	}

	now = c.now()
	c.mu.Lock()
	for _, k := range keys {
		if _, ok := out[k]; ok {
			continue
		}
		if e, ok := c.cache[k]; ok && now.Before(e.expires) {
			out[k] = e
		} else {
			// Nobody answered in time: do not block the bot, say so.
			out[k] = entry{st: stUnavailable}
		}
	}
	c.mu.Unlock()
	return out
}

func (c *Client) fetch(ctx context.Context, keys []string) {
	reply, err := c.safeResolve(ctx, keys)
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		e := entry{st: stUnavailable, expires: now.Add(FailureTTL)}
		if err == nil {
			if v, ok := reply.Values[k]; ok {
				e = entry{val: clean(v), st: stOK, expires: now.Add(TTL)}
			} else if contains(reply.Unknown, k) {
				e = entry{st: stUnknown, expires: now.Add(unknownTTL)}
			}
		}
		c.store(k, e, now)
		if cl := c.inflight[k]; cl != nil {
			close(cl.done)
			delete(c.inflight, k)
		}
	}
}

// safeResolve never lets a panicking requester take the bot down.
func (c *Client) safeResolve(ctx context.Context, keys []string) (r Reply, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = context.Canceled
		}
	}()
	return c.req.Resolve(ctx, keys)
}

// store keeps the cache bounded: expired entries go first, then an arbitrary
// one. Callers hold c.mu.
func (c *Client) store(k string, e entry, now time.Time) {
	if _, ok := c.cache[k]; !ok && len(c.cache) >= MaxCacheKeys {
		for ck, ce := range c.cache {
			if !now.Before(ce.expires) {
				delete(c.cache, ck)
			}
		}
		for ck := range c.cache {
			if len(c.cache) < MaxCacheKeys {
				break
			}
			delete(c.cache, ck)
		}
	}
	c.cache[k] = e
}

// clean makes a value safe to paste: no control characters but newline, at
// most MaxValueRunes runes.
func clean(v string) string {
	v = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 0x20 && r != 0x7f && r != utf8.RuneError {
			return r
		}
		return -1
	}, v)
	if utf8.RuneCountInString(v) > MaxValueRunes {
		v = string([]rune(v)[:MaxValueRunes])
	}
	return strings.TrimSpace(v)
}

func contains(list []string, k string) bool {
	for _, s := range list {
		if s == k {
			return true
		}
	}
	return false
}
