package botbuttons

import (
	"errors"
	"strconv"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"

	"github.com/mrjvadi/products/kit/bottext"
)

// Route is the callback prefix a bot registers Handler under.
const Route = bottext.CallbackPrefix

// Handler answers an own button that sends the operator's message. stale takes
// a press on one that no longer says anything.
func (a *Applier) Handler(stale botkit.Handler) botkit.Handler {
	return func(c *botkit.Ctx) error {
		err := a.Press(c.Context(), Route+c.Data, values(c), func(html string) error { return c.Reply(html, nil) })
		if errors.Is(err, ErrNoButton) {
			return stale(c)
		}
		return err
	}
}

// values are what every operator message may name.
func values(c *botkit.Ctx) bottext.Values {
	now := time.Now().UTC()
	v := bottext.Values{"user_id": strconv.FormatInt(c.UserID, 10), "bot_name": c.Bot.Username(),
		"date": now.Format(time.DateOnly), "time": now.Format("15:04")}
	if c.Callback != nil {
		v["first_name"], v["username"] = c.Callback.From.FirstName, c.Callback.From.Username
		if v["username"] != "" {
			v["username"] = "@" + v["username"]
		}
	}
	return v
}
