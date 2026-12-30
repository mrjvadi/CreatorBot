// Package toolerr defines the structured error every tool returns. Messages
// are written by us and never embed message text, phone numbers or secrets.
package toolerr

import (
	"errors"
	"fmt"
)

// Codes returned in Error.Code.
const (
	InvalidInput  = "invalid_input"
	PolicyRefused = "policy_refused"
	FloodWait     = "flood_wait"
	RecipientCap  = "recipient_cap"
	NotFound      = "not_found"
	Unsupported   = "unsupported"
	Telegram      = "telegram_error"
	Internal      = "internal"
	Timeout       = "timeout"
	Unavailable   = "unavailable"
)

// Error is a structured, JSON-friendly tool error.
type Error struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// New builds an Error.
func New(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// As converts any error into a structured one (unknown errors become internal
// with a generic message, so nothing unexpected leaks into results).
func As(err error) *Error {
	if err == nil {
		return nil
	}
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	return &Error{Code: Internal, Message: "internal error"}
}
