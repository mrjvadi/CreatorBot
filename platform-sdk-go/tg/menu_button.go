package tg

import "context"

// WebAppInfo names the page of a web_app button (HTTPS only).
type WebAppInfo struct {
	URL string `json:"url"`
}

// The kinds of chat menu button this platform sets or reads.
const (
	MenuDefault  = "default"
	MenuCommands = "commands"
	MenuWebApp   = "web_app"
)

// MenuButton is the button beside the message box of a private chat.
type MenuButton struct {
	Type   string      `json:"type"`
	Text   string      `json:"text,omitempty"`
	WebApp *WebAppInfo `json:"web_app,omitempty"`
}

// SetChatMenuButton sets the bot's default menu button.
func (c *Client) SetChatMenuButton(ctx context.Context, b MenuButton) error {
	return c.call(ctx, "setChatMenuButton", map[string]any{"menu_button": b}, nil)
}

// GetChatMenuButton reads the bot's default menu button.
func (c *Client) GetChatMenuButton(ctx context.Context) (MenuButton, error) {
	var b MenuButton
	err := c.call(ctx, "getChatMenuButton", map[string]any{}, &b)
	return b, err
}
