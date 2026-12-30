package tg

import "context"

// BotCommand is one entry of the bot's command menu. Command is 1-32 chars of
// lowercase latin letters, digits and underscore, without the slash;
// Description is 1-256 chars.
type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// SetMyCommands replaces the bot's command menu (default scope, all languages).
func (c *Client) SetMyCommands(ctx context.Context, cmds []BotCommand) error {
	if cmds == nil {
		cmds = []BotCommand{}
	}
	return c.call(ctx, "setMyCommands", struct {
		Commands []BotCommand `json:"commands"`
	}{cmds}, nil)
}

// BotCommandScope says who sees a command menu (Bot API BotCommandScope).
// Only the two scopes the platform uses are modelled: all chats (default) and
// one chat.
type BotCommandScope struct {
	Type   string `json:"type"`
	ChatID int64  `json:"chat_id,omitempty"`
}

// ScopeDefault is the menu everybody sees unless a narrower scope overrides it.
func ScopeDefault() BotCommandScope { return BotCommandScope{Type: "default"} }

// ScopeChat is the menu one chat sees; in a private chat that is one person
// (for example an admin's extra commands).
func ScopeChat(chatID int64) BotCommandScope { return BotCommandScope{Type: "chat", ChatID: chatID} }

// SetMyCommandsScoped replaces the command menu of scope (all languages).
func (c *Client) SetMyCommandsScoped(ctx context.Context, scope BotCommandScope, cmds []BotCommand) error {
	if cmds == nil {
		cmds = []BotCommand{}
	}
	return c.call(ctx, "setMyCommands", struct {
		Commands []BotCommand    `json:"commands"`
		Scope    BotCommandScope `json:"scope"`
	}{cmds, scope}, nil)
}

// DeleteMyCommandsScoped removes the menu of scope, so the chat falls back to
// the default menu.
func (c *Client) DeleteMyCommandsScoped(ctx context.Context, scope BotCommandScope) error {
	return c.call(ctx, "deleteMyCommands", struct {
		Scope BotCommandScope `json:"scope"`
	}{scope}, nil)
}

// SetMyCommandsForChat is SetMyCommandsScoped(ScopeChat(chatID), cmds).
func (c *Client) SetMyCommandsForChat(ctx context.Context, chatID int64, cmds []BotCommand) error {
	return c.SetMyCommandsScoped(ctx, ScopeChat(chatID), cmds)
}

// DeleteMyCommandsForChat is DeleteMyCommandsScoped(ScopeChat(chatID)).
func (c *Client) DeleteMyCommandsForChat(ctx context.Context, chatID int64) error {
	return c.DeleteMyCommandsScoped(ctx, ScopeChat(chatID))
}

// SetMyCommandsLang replaces the menu of scope for users whose Telegram app is
// in languageCode (ISO 639-1); "" is the menu of every other language.
func (c *Client) SetMyCommandsLang(ctx context.Context, scope BotCommandScope, languageCode string, cmds []BotCommand) error {
	if cmds == nil {
		cmds = []BotCommand{}
	}
	return c.call(ctx, "setMyCommands", struct {
		Commands     []BotCommand    `json:"commands"`
		Scope        BotCommandScope `json:"scope"`
		LanguageCode string          `json:"language_code,omitempty"`
	}{cmds, scope, languageCode}, nil)
}

// DeleteMyCommandsLang removes the menu of scope for languageCode.
func (c *Client) DeleteMyCommandsLang(ctx context.Context, scope BotCommandScope, languageCode string) error {
	return c.call(ctx, "deleteMyCommands", struct {
		Scope        BotCommandScope `json:"scope"`
		LanguageCode string          `json:"language_code,omitempty"`
	}{scope, languageCode}, nil)
}

// SetMyDescription sets the text shown in an empty chat with the bot, for users
// whose app is in languageCode; "" is every other language. An empty text
// removes it.
func (c *Client) SetMyDescription(ctx context.Context, languageCode, text string) error {
	return c.call(ctx, "setMyDescription", struct {
		Description  string `json:"description"`
		LanguageCode string `json:"language_code,omitempty"`
	}{text, languageCode}, nil)
}

// GetMyDescription is the description in force for languageCode.
func (c *Client) GetMyDescription(ctx context.Context, languageCode string) (string, error) {
	var out struct {
		Description string `json:"description"`
	}
	err := c.call(ctx, "getMyDescription", struct {
		LanguageCode string `json:"language_code,omitempty"`
	}{languageCode}, &out)
	return out.Description, err
}

// SetMyShortDescription is SetMyDescription for the text on the bot's profile.
func (c *Client) SetMyShortDescription(ctx context.Context, languageCode, text string) error {
	return c.call(ctx, "setMyShortDescription", struct {
		ShortDescription string `json:"short_description"`
		LanguageCode     string `json:"language_code,omitempty"`
	}{text, languageCode}, nil)
}

// GetMyShortDescription is the short description in force for languageCode.
func (c *Client) GetMyShortDescription(ctx context.Context, languageCode string) (string, error) {
	var out struct {
		ShortDescription string `json:"short_description"`
	}
	err := c.call(ctx, "getMyShortDescription", struct {
		LanguageCode string `json:"language_code,omitempty"`
	}{languageCode}, &out)
	return out.ShortDescription, err
}
