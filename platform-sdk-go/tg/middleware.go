package tg

import (
	"context"
	"encoding/json"
)

// Send posts one method's encoded parameters and returns Telegram's result.
type Send func(ctx context.Context, body []byte) (json.RawMessage, error)

// Middleware sees every Bot API call of this client (not file downloads): it
// may change the parameters, send more than once and read the result. It must
// be safe for concurrent use.
type Middleware func(ctx context.Context, method string, body []byte, send Send) (json.RawMessage, error)

// Wrap sets the client's middleware, replacing any earlier one; nil removes it.
func (c *Client) Wrap(m Middleware) {
	if m == nil {
		c.middleware.Store(nil)
		return
	}
	c.middleware.Store(&m)
}
