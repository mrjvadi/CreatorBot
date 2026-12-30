package botkit

import (
	"errors"
	"strings"
)

// Telegram: a start payload is up to 64 characters of A-Z a-z 0-9 _ -
// (https://core.telegram.org/bots/features#deep-linking).
const MaxPayload = 64

// ErrBadPayload is a deep-link payload Telegram would not deliver.
var ErrBadPayload = errors.New("botkit: invalid deep-link payload")

// ErrBadUsername is not a Telegram bot username.
var ErrBadUsername = errors.New("botkit: invalid bot username")

// ValidPayload checks a start payload.
func ValidPayload(p string) bool {
	if p == "" || len(p) > MaxPayload {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func validUsername(u string) bool {
	if len(u) < 5 || len(u) > 32 {
		return false
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// DeepLink builds https://t.me/<bot>?start=<payload>. A leading "@" on bot is
// accepted. An empty payload gives the plain bot link.
func DeepLink(bot, payload string) (string, error) {
	bot = strings.TrimPrefix(bot, "@")
	if !validUsername(bot) {
		return "", ErrBadUsername
	}
	if payload == "" {
		return "https://t.me/" + bot, nil
	}
	if !ValidPayload(payload) {
		return "", ErrBadPayload
	}
	return "https://t.me/" + bot + "?start=" + payload, nil
}

// StartPayload extracts the payload of a "/start <payload>" message text. ok is
// false when the text is not /start, carries no payload, or carries an invalid
// one; the payload is user-controlled, so a handler must still treat it as
// untrusted input.
func StartPayload(text string) (payload string, ok bool) {
	cmd, args := parseCommand(text, "")
	if cmd != "start" || !ValidPayload(args) {
		return "", false
	}
	return args, true
}
