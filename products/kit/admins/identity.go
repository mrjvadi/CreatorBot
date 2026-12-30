package admins

// Identity is what a panel's «me» route says: the signed-in admin and the bot.
type Identity struct {
	View
	Instance    string `json:"instance"`
	BotUsername string `json:"bot_username"`
	Bus         bool   `json:"bus"`
	// BotLang is the language the bot speaks; the panel starts in it.
	BotLang string `json:"bot_lang,omitempty"`
}

// Identity builds it.
func (h HTTP[P]) Identity(a Admin[P], instance, botUsername string, bus bool) Identity {
	return Identity{View: h.View(a), Instance: instance, BotUsername: botUsername, Bus: bus}
}
