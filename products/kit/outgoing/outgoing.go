// Package outgoing is how a product reaches addresses somebody else named (a
// customer's panel) and Telegram when it runs on the restricted network, which
// has no route out: through the platform's two proxies, and never directly
// (edge/SPEC-FLEET.md, "Requests out"). Without the variables of that network
// everything here is the ordinary direct transport.
package outgoing

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// ErrNoExit means no outgoing server can take the request now. The address was
// not reached.
var ErrNoExit = errors.New("outgoing: no outgoing server can take the request")

const (
	openTimeout = 20 * time.Second
	askTimeout  = 8 * time.Second
	// idleConn is shorter than the proxies' idle limit, so a connection is not
	// picked up again just as it is closed.
	idleConn = 30 * time.Second
)

// Exit is this instance's way out.
type Exit struct {
	on bool
	// proxy is nil when the variable is set and unusable: nothing connects.
	proxy *url.URL
	// allow is the host-only private-destination exception (guard.go);
	// allowBroken means the host set it malformed and direct dials refuse.
	allow       []netip.Prefix
	allowBroken bool
}

// FromEnv reads the instance's way out from its environment.
func FromEnv() Exit {
	e := New(os.Getenv(productv1.EnvOutgoingURL))
	e.allow, e.allowBroken = allowFromEnv()
	return e
}

// New is the way out through the proxy at raw; "" means direct.
func New(raw string) Exit {
	if raw == "" {
		return Exit{}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User == nil {
		return Exit{on: true}
	}
	return Exit{on: true, proxy: u}
}

// On reports whether requests leave through the proxy.
func (e Exit) On() bool { return e.on }

// Transport is a new transport for addresses outside the platform. Direct
// mode is guarded: only public destinations are dialed (guard.go), and no
// environment proxy is honoured. Proxy mode makes every connection through
// the proxy, which refuses internal destinations itself.
func Transport() *http.Transport { return FromEnv().Transport() }

// Transport is described at the package function.
func (e Exit) Transport() *http.Transport {
	tr := defaultTransport().Clone()
	tr.Proxy = nil
	if e.on {
		tr.DialContext = e.dial
		tr.IdleConnTimeout = idleConn
	} else {
		tr.DialContext = e.dialDirect
	}
	return tr
}

func defaultTransport() *http.Transport {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		return tr
	}
	return &http.Transport{}
}

// UseTelegramProxy sends every client of the default transport, which is what
// talks to Telegram, through the Telegram proxy, when the instance has one.
// Call it once, before the process starts its work.
func UseTelegramProxy() {
	raw := os.Getenv(productv1.EnvTelegramProxyURL)
	if raw == "" {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		// Without a route out there is no other way: the calls fail and say so.
		return
	}
	defaultTransport().Proxy = http.ProxyURL(u)
}

func (e Exit) authorization() string {
	password, _ := e.proxy.User.Password()
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(e.proxy.User.Username()+":"+password))
}

// buffered keeps what was read past the proxy's answer.
type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

// dial asks the proxy for a connection to address. No error carries the
// proxy's address, which holds the credential.
func (e Exit) dial(ctx context.Context, _, address string) (net.Conn, error) {
	if e.allowBroken {
		// A malformed host allow-list fails closed in proxy mode too.
		return nil, ErrForbiddenDestination
	}
	if e.proxy == nil {
		return nil, ErrNoExit
	}
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", e.proxy.Host)
	if err != nil {
		return nil, ErrNoExit
	}
	br, err := e.connect(ctx, conn, address)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return buffered{Conn: conn, r: br}, nil
}

func (e Exit) connect(ctx context.Context, conn net.Conn, address string) (*bufio.Reader, error) {
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: address}, Host: address,
		Header: http.Header{"Proxy-Authorization": {e.authorization()}}}
	if err := req.Write(conn); err != nil {
		return nil, ErrNoExit
	}
	br := bufio.NewReader(conn)
	// The answer to a CONNECT has no body; closing it would read the tunnel.
	res, err := http.ReadResponse(br, req) //nolint:bodyclose
	if err != nil {
		return nil, ErrNoExit
	}
	switch {
	case res.StatusCode == http.StatusOK:
		return br, conn.SetDeadline(time.Time{})
	case res.StatusCode == http.StatusProxyAuthRequired || res.Header.Get(productv1.HeaderOutgoingReason) == productv1.OutgoingNoExit:
		return nil, ErrNoExit
	case res.StatusCode == http.StatusForbidden:
		return nil, errors.New("outgoing: that address may not be reached")
	}
	return nil, fmt.Errorf("outgoing: the address could not be reached (%d)", res.StatusCode)
}

// Info is the address panels see and the owner's choice about it.
type Info struct {
	Address string `json:"address"`
	Stay    bool   `json:"stay"`
	Up      bool   `json:"up"`
}

// Info asks the proxy about this instance's way out.
func (e Exit) Info(ctx context.Context) (Info, error) {
	var out Info
	body, err := e.call(ctx, http.MethodGet, nil, http.StatusOK)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, ErrNoExit
	}
	return out, nil
}

// Down reports, after a request through the proxy failed, that the way out is
// what failed: the proxy does not answer or cannot reach its server now. False
// for a direct instance.
func (e Exit) Down(ctx context.Context) bool {
	if !e.on {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	info, err := e.Info(ctx)
	return err != nil || !info.Up
}

// SetStay records whether to keep the address while its server is silent.
func (e Exit) SetStay(ctx context.Context, stay bool) error {
	body, err := json.Marshal(map[string]bool{"stay": stay})
	if err != nil {
		return err
	}
	_, err = e.call(ctx, http.MethodPost, body, http.StatusNoContent)
	return err
}

func (e Exit) call(ctx context.Context, method string, body []byte, want int) ([]byte, error) {
	if e.proxy == nil {
		return nil, ErrNoExit
	}
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+e.proxy.Host+"/exit", bytes.NewReader(body))
	if err != nil {
		return nil, ErrNoExit
	}
	req.Header.Set("Proxy-Authorization", e.authorization())
	tr := &http.Transport{DisableKeepAlives: true}
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return nil, ErrNoExit
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != want {
		return nil, ErrNoExit
	}
	return io.ReadAll(io.LimitReader(res.Body, 4096))
}
