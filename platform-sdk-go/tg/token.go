package tg

import (
	"fmt"
	"strings"
)

// SetToken makes every later request use token, for a bot whose token is
// changed while it runs. A request already in flight keeps the old one, so a
// poller is stopped first and started again after.
func (c *Client) SetToken(token string) error {
	token = strings.TrimSpace(token)
	if token == "" || !strings.Contains(token, ":") {
		return fmt.Errorf("tg: a bot token is required and looks like <id>:<secret>")
	}
	c.token.Store(&token)
	return nil
}

func (c *Client) secret() string { return *c.token.Load() }
