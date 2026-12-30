// Package connect builds the gotd client: honest device identity, optional
// SOCKS5 proxy for the MTProto connection, encrypted session storage.
package connect

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"runtime"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/dcs"
	"golang.org/x/net/proxy"
)

// Version is reported to Telegram as the app version.
const Version = "0.1.0"

// Options for NewClient.
type Options struct {
	APIID   int
	APIHash string
	Store   session.Storage
	// Proxy is a socks5://[user:pass@]host:port URL; empty means direct.
	Proxy string
	// UpdateHandler is only needed during QR login.
	UpdateHandler telegram.UpdateHandler
}

// Device is the honest client identity: it says what it is.
func Device() telegram.DeviceConfig {
	return telegram.DeviceConfig{
		DeviceModel:    "tgagent",
		SystemVersion:  fmt.Sprintf("%s %s", runtime.GOOS, runtime.GOARCH),
		AppVersion:     "tgagent " + Version,
		SystemLangCode: "en",
		LangCode:       "en",
	}
}

// DialerFromProxy builds a dial function for a socks5:// URL.
func DialerFromProxy(raw string) (dcs.DialFunc, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("TGAGENT_PROXY is not a valid URL")
	}
	if u.Scheme != "socks5" && u.Scheme != "socks5h" {
		return nil, fmt.Errorf("TGAGENT_PROXY must look like socks5://host:port (got scheme %q)", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("TGAGENT_PROXY has no host")
	}
	var auth *proxy.Auth
	if u.User != nil {
		pw, _ := u.User.Password()
		auth = &proxy.Auth{User: u.User.Username(), Password: pw}
	}
	d, err := proxy.SOCKS5("tcp", u.Host, auth, proxy.Direct)
	if err != nil {
		return nil, err
	}
	cd, ok := d.(proxy.ContextDialer)
	if !ok {
		return func(ctx context.Context, network, addr string) (net.Conn, error) { return d.Dial(network, addr) }, nil
	}
	return cd.DialContext, nil
}

// NewClient builds a client; it does not connect.
func NewClient(o Options) (*telegram.Client, error) {
	opts := telegram.Options{
		SessionStorage: o.Store,
		Device:         Device(),
		UpdateHandler:  o.UpdateHandler,
	}
	if o.Proxy != "" {
		dial, err := DialerFromProxy(o.Proxy)
		if err != nil {
			return nil, err
		}
		opts.Resolver = dcs.Plain(dcs.PlainOptions{Dial: dial})
	}
	return telegram.NewClient(o.APIID, o.APIHash, opts), nil
}
