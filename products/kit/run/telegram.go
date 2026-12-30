package run

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// EnvTelegramAPIBase optionally points the bot at another Telegram Bot API
// server (the self-hosted one lifts the 50 MB download limit; a test aims it
// at a fake). Unset or empty means api.telegram.org. It is infrastructure, so
// it comes from the host's env file, never from the renter's settings.
const EnvTelegramAPIBase = "TELEGRAM_API_BASE"

// ParseAPIBase validates TELEGRAM_API_BASE. Empty (after trimming) returns ""
// meaning "use the default". Otherwise it must be an absolute http or https URL
// with a host and no query, fragment or credentials; a trailing slash is
// tolerated. The error never carries the raw value.
func ParseAPIBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%s is not a valid URL", EnvTelegramAPIBase)
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%s must be an absolute http or https URL", EnvTelegramAPIBase)
	case u.Hostname() == "":
		return "", fmt.Errorf("%s must include a host", EnvTelegramAPIBase)
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#"):
		return "", fmt.Errorf("%s must not have a query or fragment", EnvTelegramAPIBase)
	case u.User != nil:
		return "", fmt.Errorf("%s must not carry credentials", EnvTelegramAPIBase)
	}
	return strings.TrimRight(raw, "/"), nil
}

// NewTelegram builds the Bot API client; base "" is the public API.
func NewTelegram(token, base string) (*tg.Client, error) {
	opts := []tg.Option{tg.WithHTTPClient(&http.Client{Timeout: 70 * time.Second})}
	if base != "" {
		opts = append(opts, tg.WithBase(base))
	}
	c, err := tg.New(token, opts...)
	if err != nil {
		return nil, Fail(productv1.ExitConfigInvalid, fmt.Errorf("telegram: %w", err))
	}
	return c, nil
}

type botIdentity interface {
	GetMe(ctx context.Context) (tg.User, error)
}

// Handshake asks Telegram who the token belongs to. A 401 is final: the token
// is wrong and retrying cannot help. Any other failure may be the network.
func Handshake(ctx context.Context, c botIdentity) (tg.User, error) {
	me, err := c.GetMe(ctx)
	var apiErr *tg.APIError
	switch {
	case err == nil:
		return me, nil
	case errors.As(err, &apiErr) && apiErr.Code == http.StatusUnauthorized:
		return me, Failf(productv1.ExitConfigInvalid, "telegram: the bot token is not accepted")
	}
	return me, fmt.Errorf("telegram: %w", err)
}

// DialTelegram is the whole Telegram start: the base from the environment,
// the client, and the getMe handshake.
func DialTelegram(ctx context.Context, log *slog.Logger, token string) (*tg.Client, tg.User, error) {
	base, err := ParseAPIBase(os.Getenv(EnvTelegramAPIBase))
	if err != nil {
		return nil, tg.User{}, Fail(productv1.ExitConfigInvalid, fmt.Errorf("configuration: %w", err))
	}
	if base != "" {
		log.Info("telegram: using a non-default Bot API base", "base", base)
	}
	c, err := NewTelegram(token, base)
	if err != nil {
		return nil, tg.User{}, err
	}
	me, err := Handshake(ctx, c)
	if err != nil {
		return nil, tg.User{}, err
	}
	log.Info("telegram", "bot", me.Username, "id", me.ID)
	return c, me, nil
}
