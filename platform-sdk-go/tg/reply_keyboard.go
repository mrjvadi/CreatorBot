package tg

// ReplyKeyboardMarkup is a custom keyboard that replaces the phone keyboard
// (https://core.telegram.org/bots/api#replykeyboardmarkup).
type ReplyKeyboardMarkup struct {
	Keyboard              [][]KeyboardButton `json:"keyboard"`
	IsPersistent          bool               `json:"is_persistent,omitempty"`
	ResizeKeyboard        bool               `json:"resize_keyboard,omitempty"`
	OneTimeKeyboard       bool               `json:"one_time_keyboard,omitempty"`
	InputFieldPlaceholder string             `json:"input_field_placeholder,omitempty"`
}

// ReplyKeyboardRemove takes a custom keyboard away.
type ReplyKeyboardRemove struct {
	RemoveKeyboard bool `json:"remove_keyboard"` // always true
}

// KeyboardButton is one button of a reply keyboard.
type KeyboardButton struct {
	Text           string                      `json:"text"`
	RequestUsers   *KeyboardButtonRequestUsers `json:"request_users,omitempty"`
	RequestContact bool                        `json:"request_contact,omitempty"`
	// IconCustomEmojiID shows a custom emoji before the text (it needs the bot
	// owner to have Premium, or a Fragment username).
	IconCustomEmojiID string `json:"icon_custom_emoji_id,omitempty"`
	// Style colors the button: "primary", "success" or "danger".
	Style string `json:"style,omitempty"`
}

// KeyboardButtonRequestUsers makes the button open Telegram's user picker; the
// answer arrives as Message.UsersShared. The bot learns a user id without the
// person typing it, which is why a transfer screen uses it.
type KeyboardButtonRequestUsers struct {
	// RequestID is echoed back in UsersShared so the bot knows which button.
	RequestID int `json:"request_id"`
	// UserIsBot filters the picker: nil means either.
	UserIsBot       *bool `json:"user_is_bot,omitempty"`
	UserIsPremium   *bool `json:"user_is_premium,omitempty"`
	MaxQuantity     int   `json:"max_quantity,omitempty"` // 1-10, default 1
	RequestName     bool  `json:"request_name,omitempty"`
	RequestUsername bool  `json:"request_username,omitempty"`
	RequestPhoto    bool  `json:"request_photo,omitempty"`
}

// SharedUser is one user picked through KeyboardButtonRequestUsers.
type SharedUser struct {
	UserID    int64  `json:"user_id"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	Username  string `json:"username,omitempty"`
}

// UsersShared is the answer to a KeyboardButtonRequestUsers.
type UsersShared struct {
	RequestID int          `json:"request_id"`
	Users     []SharedUser `json:"users"`
}
