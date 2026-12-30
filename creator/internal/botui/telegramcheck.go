package botui

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// BotInfo is what Telegram says about a token.
type BotInfo struct {
	ID       int64
	Username string
	Title    string // the bot's display name
}

// errTelegramDown is a getMe that failed for any reason but a refused token.
var errTelegramDown = errors.New("botui: telegram could not be reached")

// ErrBadToken is a token Telegram does not recognise.
var ErrBadToken = errors.New("botui: telegram does not recognise this token")

// TokenChecker resolves a rented bot's token to the bot it belongs to. It is
// the same check the web console makes before a purchase: a mistyped token
// would otherwise provision a bot that never starts.
type TokenChecker interface {
	Check(ctx context.Context, token string) (BotInfo, error)
}

var tokenShape = regexp.MustCompile(`^\d{5,}:[A-Za-z0-9_-]{30,}$`)

// LooksLikeToken checks the shape of a bot token without a network call.
func LooksLikeToken(s string) bool { return tokenShape.MatchString(strings.TrimSpace(s)) }

// TelegramChecker calls getMe with the token. Base is empty for Telegram, or
// a test server's URL. Errors never carry the token (tg strips the URL).
type TelegramChecker struct{ Base string }

func (t TelegramChecker) Check(ctx context.Context, token string) (BotInfo, error) {
	token = strings.TrimSpace(token)
	if !LooksLikeToken(token) {
		return BotInfo{}, ErrBadToken
	}
	var opts []tg.Option
	if t.Base != "" {
		opts = append(opts, tg.WithBase(t.Base))
	}
	opts = append(opts, tg.WithHTTPClient(&http.Client{Timeout: 10 * time.Second}))
	c, err := tg.New(token, opts...)
	if err != nil {
		return BotInfo{}, ErrBadToken
	}
	me, err := c.GetMe(ctx)
	if err != nil {
		var ae *tg.APIError
		if errors.As(err, &ae) && (ae.Code == 401 || ae.Code == 404) {
			return BotInfo{}, ErrBadToken
		}
		return BotInfo{}, errTelegramDown
	}
	if me.Username == "" {
		return BotInfo{}, ErrBadToken
	}
	return BotInfo{ID: me.ID, Username: me.Username, Title: me.FirstName}, nil
}
