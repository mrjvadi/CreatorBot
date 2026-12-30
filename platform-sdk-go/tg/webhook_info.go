package tg

import "context"

// WebhookInfo is how Telegram delivers a bot's updates. URL is empty when the
// bot polls. The URL and the error text may hold secrets of the bot's setup:
// keep them inside the process that holds the token.
type WebhookInfo struct {
	URL              string `json:"url"`
	PendingUpdates   int    `json:"pending_update_count"`
	LastErrorDate    int64  `json:"last_error_date"`
	LastErrorMessage string `json:"last_error_message"`
}

// GetWebhookInfo reads the bot's webhook state.
func (c *Client) GetWebhookInfo(ctx context.Context) (WebhookInfo, error) {
	var out WebhookInfo
	err := c.call(ctx, "getWebhookInfo", nil, &out)
	return out, err
}
