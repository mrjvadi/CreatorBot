// Package gwkit is what the gateway drivers share: bounded HTTP calls with the
// credentials masked out of every error, lenient reading of JSON answers, the
// driver description and the toman/rial conversion.
package gwkit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

const (
	// Timeout bounds one call, MaxBody what is read of an answer.
	Timeout = 20 * time.Second
	MaxBody = 1 << 20
	saidMax = 200
)

// Conn calls one provider.
type Conn struct {
	name    string
	http    http.Client
	secrets []string
}

// NewConn makes a Conn that never follows a redirect. secrets are masked in
// everything it reports.
func NewConn(name string, h *http.Client, secrets ...string) *Conn {
	c := &Conn{name: name}
	if h != nil {
		c.http = *h
	}
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, s := range secrets {
		if len(s) >= 4 {
			c.secrets = append(c.secrets, s)
		}
	}
	return c
}

// Req is one call: at most one of JSON and Form is the body.
type Req struct {
	JSON   any
	Form   url.Values
	Header map[string]string
	// Text accepts an answer that is not a JSON object.
	Text bool
	// Keep5xx returns a server error to the driver, which reads it.
	Keep5xx bool
}

// Res is an answer.
type Res struct {
	Status int
	Body   Obj
	Text   string
}

// OK reports a 2xx answer.
func (r Res) OK() bool { return r.Status >= 200 && r.Status < 300 }

// Do calls the provider. An error is ErrUnavailable (nothing to believe) or,
// for 401 and 403, a *gateway.Refused the owner must act on. It never carries
// the address, the body or the transport's words.
func (c *Conn) Do(ctx context.Context, method, address string, r Req) (Res, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	body, kind, err := r.encode()
	if err != nil {
		return Res{}, c.Unavailable("cannot build the request")
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return Res{}, c.Unavailable("cannot build the request")
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range r.Header {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Res{}, c.Unavailable("out of reach")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil || len(raw) > MaxBody {
		return Res{}, c.Unavailable("answer too large or cut off")
	}
	res := Res{Status: resp.StatusCode, Body: parse(raw), Text: strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))}
	return res, c.judge(res, r)
}

// judge says whether an answer is one a driver may read.
func (c *Conn) judge(res Res, r Req) error {
	switch {
	case res.Status == http.StatusUnauthorized || res.Status == http.StatusForbidden:
		return c.Refused(fmt.Sprintf("http_%d", res.Status), true, res.Body.Message())
	case res.Status >= 300 && res.Status < 400, res.Status == http.StatusTooManyRequests,
		res.Status >= 500 && !r.Keep5xx:
		return c.Unavailable(fmt.Sprintf("HTTP %d", res.Status))
	case res.Body == nil && !r.Text:
		return c.Unavailable(fmt.Sprintf("HTTP %d without a JSON answer", res.Status))
	}
	return nil
}

func (r Req) encode() (io.Reader, string, error) {
	switch {
	case r.JSON != nil:
		b, err := json.Marshal(r.JSON)
		return bytes.NewReader(b), "application/json", err
	case r.Form != nil:
		return strings.NewReader(r.Form.Encode()), "application/x-www-form-urlencoded", nil
	}
	return http.NoBody, "", nil
}

// Unavailable wraps ErrUnavailable; what must be the driver's own words.
func (c *Conn) Unavailable(what string) error {
	return fmt.Errorf("%s: %s: %w", c.name, c.Mask(what), gateway.ErrUnavailable)
}

// Refused is a definite refusal; msg may be the provider's words.
func (c *Conn) Refused(code string, setup bool, msg string) *gateway.Refused {
	return &gateway.Refused{Code: c.name + ":" + c.Mask(code), Msg: c.Mask(msg), Setup: setup}
}

var longDigits = regexp.MustCompile(`\d{12,19}`)

// Mask removes the credentials and card-like numbers, and cuts long words short.
func (c *Conn) Mask(s string) string {
	for _, secret := range c.secrets {
		s = strings.ReplaceAll(s, secret, "***")
	}
	s = longDigits.ReplaceAllString(s, "****")
	if r := []rune(s); len(r) > saidMax {
		s = string(r[:saidMax])
	}
	return s
}
