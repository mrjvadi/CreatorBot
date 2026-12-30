package botkit

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

// ErrTable maps a service reply error to a short message for the user. Keys
// are tried in order: the error's reason (errorsv1.Reason), then its code
// (errorsv1.Code), then "" as the table's own default. Each bot supplies its
// own table; the text is the bot's, never the service's.
type ErrTable map[string]string

// DefaultInternal is shown when nothing in the table matches.
const DefaultInternal = "مشکلی پیش آمد. لطفاً کمی بعد دوباره تلاش کنید."

// ErrIDLabel precedes the support id.
const ErrIDLabel = "کد پیگیری:"

// NewCorrelationID returns a short id the user can quote to support.
func NewCorrelationID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Humanize turns err into the message the user sees, and logs the detail
// (full error, code, reason) under a fresh correlation id that is appended to
// the message so support can find the log line. Internal text from the error
// is never shown. The returned text is HTML-safe (table text is trusted; id is
// hex).
func Humanize(log *slog.Logger, table ErrTable, err error) (text, id string) {
	id = NewCorrelationID()
	code := errorsv1.CodeOf(err)
	reason := errorsv1.Reason(err)
	msg, ok := "", false
	if reason != "" {
		msg, ok = table[reason]
	}
	if !ok && code != "" {
		msg, ok = table[string(code)]
	}
	if !ok {
		msg, ok = table[""]
	}
	if !ok {
		msg = DefaultInternal
	}
	if log != nil {
		var e *errorsv1.Error
		retry := errors.As(err, &e) && e.Retryable
		log.Error("request failed", "correlation_id", id, "code", string(code), "reason", reason, "retryable", retry, "err", err)
	}
	return msg + "\n\n" + ErrIDLabel + " <code>" + id + "</code>", id
}
