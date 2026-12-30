// Package telegram checks a bot token with Telegram's getMe before the
// platform accepts it: a bot created from a mistyped token would provision,
// fail to start, and cost a round of support. The token is sent to Telegram
// and to nobody else, and never logged.
package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Checker resolves a token to the bot it belongs to.
type Checker interface {
	GetMe(ctx context.Context, token string) (Me, error)
}

// Me is what Telegram says about the bot.
type Me struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Title    string `json:"first_name"`
}

// ErrBadToken reports a token Telegram does not recognise.
type ErrBadToken struct{ Description string }

func (e ErrBadToken) Error() string { return "telegram: token refused: " + e.Description }

var tokenShape = regexp.MustCompile(`^\d{5,}:[A-Za-z0-9_-]{30,}$`)

// LooksLikeToken checks the shape without a network call, for early refusal.
func LooksLikeToken(token string) bool { return tokenShape.MatchString(strings.TrimSpace(token)) }

// Client calls api.telegram.org.
type Client struct {
	http *http.Client
	base string
}

// New builds a client; base is empty for Telegram or a test server's URL.
func New(base string) *Client {
	if base == "" {
		base = "https://api.telegram.org"
	}
	return &Client{http: &http.Client{Timeout: 10 * time.Second}, base: strings.TrimRight(base, "/")}
}

// GetMe asks Telegram who the token is.
func (c *Client) GetMe(ctx context.Context, token string) (Me, error) {
	token = strings.TrimSpace(token)
	if !LooksLikeToken(token) {
		return Me{}, ErrBadToken{Description: "not a bot token"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/bot"+token+"/getMe", nil)
	if err != nil {
		return Me{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The token is in the URL; the error must not carry it.
		return Me{}, fmt.Errorf("telegram: getMe: request failed")
	}
	defer resp.Body.Close()
	var body struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      Me     `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Me{}, fmt.Errorf("telegram: getMe: unreadable reply")
	}
	if !body.OK {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound {
			return Me{}, ErrBadToken{Description: body.Description}
		}
		return Me{}, fmt.Errorf("telegram: getMe: %s", body.Description)
	}
	if body.Result.Username == "" {
		return Me{}, fmt.Errorf("telegram: getMe: no username in reply")
	}
	return body.Result, nil
}
