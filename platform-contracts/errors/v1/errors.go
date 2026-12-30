// Package errorsv1 defines the single error envelope every service in the
// ecosystem speaks. See rules PC-07.
//
// This package has no dependency outside the standard library and performs no
// I/O. Mapping an Error onto a transport (NATS reply, HTTP status) belongs in
// platform-sdk-go, not here.
package errorsv1

import (
	"errors"
	"fmt"
)

// Code is a stable, human-readable error code. It is a string, not an integer,
// so that it stays meaningful in logs and in a JSON payload, and so that adding
// a code never renumbers an existing one.
type Code string

const (
	// CodeInvalidArgument — the request is malformed or violates a constraint.
	// Retrying the identical request will fail identically.
	CodeInvalidArgument Code = "invalid_argument"

	// CodeNotFound — the addressed entity does not exist.
	CodeNotFound Code = "not_found"

	// CodeAlreadyExists — creating would collide with an existing entity.
	CodeAlreadyExists Code = "already_exists"

	// CodeFailedPrecondition — the system is in a state where the operation
	// cannot be carried out (e.g. insufficient balance). Retrying without
	// changing that state will fail identically.
	CodeFailedPrecondition Code = "failed_precondition"

	// CodeUnauthenticated — the caller did not prove who it is.
	CodeUnauthenticated Code = "unauthenticated"

	// CodePermissionDenied — the caller is known but not allowed.
	CodePermissionDenied Code = "permission_denied"

	// CodeConflict — a concurrent change lost a race. Safe to retry after
	// re-reading state.
	CodeConflict Code = "conflict"

	// CodeResourceExhausted — quota or rate limit. Retryable after a delay.
	CodeResourceExhausted Code = "resource_exhausted"

	// CodeUnavailable — a dependency is down or unreachable. Retryable.
	CodeUnavailable Code = "unavailable"

	// CodeDeadlineExceeded — the operation did not finish in time. Retryable
	// only if the operation is idempotent; the caller decides.
	CodeDeadlineExceeded Code = "deadline_exceeded"

	// CodeInternal — an unexpected failure. Never retried automatically,
	// because the cause is unknown.
	CodeInternal Code = "internal"
)

// retryableByDefault marks the codes an automatic retry helper may act on.
// CodeDeadlineExceeded is deliberately absent: whether a timed-out call may be
// replayed depends on whether the operation is idempotent, which only the
// caller knows. See SDK-05.
var retryableByDefault = map[Code]bool{
	CodeUnavailable:       true,
	CodeResourceExhausted: true,
	CodeConflict:          true,
}

// Error is the wire representation of a failure. Every service returns this
// shape; no service invents its own.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`

	// Details carries structured, machine-readable context. It must never hold
	// secrets, tokens, raw user message bodies, or key material (G-35).
	Details map[string]string `json:"details,omitempty"`

	// Retryable tells the caller whether an automatic retry is permitted. It is
	// transmitted explicitly rather than derived from Code, so that a service
	// can mark a normally-retryable failure as final.
	Retryable bool `json:"retryable"`

	// cause is the underlying Go error. It is never serialized: it may contain
	// internal detail that must not cross a service boundary.
	cause error
}

// New builds an Error, defaulting Retryable from the code.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message, Retryable: retryableByDefault[code]}
}

// Newf is New with formatting.
func Newf(code Code, format string, args ...any) *Error {
	return New(code, fmt.Sprintf(format, args...))
}

// Wrap attaches a cause. The cause stays local and is not serialized.
func Wrap(code Code, message string, cause error) *Error {
	e := New(code, message)
	e.cause = cause
	return e
}

// WithDetail returns a copy carrying one more detail entry.
func (e *Error) WithDetail(key, value string) *Error {
	c := *e
	c.Details = make(map[string]string, len(e.Details)+1)
	for k, v := range e.Details {
		c.Details[k] = v
	}
	c.Details[key] = value
	return &c
}

// WithRetryable overrides the default retry disposition.
func (e *Error) WithRetryable(retryable bool) *Error {
	c := *e
	c.Retryable = retryable
	return &c
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap exposes the cause to errors.Is / errors.As.
func (e *Error) Unwrap() error { return e.cause }

// Is lets errors.Is match on Code alone, so a caller can write
// errors.Is(err, errorsv1.New(errorsv1.CodeNotFound, "")).
func (e *Error) Is(target error) bool {
	var t *Error
	if !errors.As(target, &t) {
		return false
	}
	return e.Code == t.Code
}

// CodeOf reports the code carried by err, or CodeInternal when err is not an
// *Error. A nil error yields the empty Code.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeInternal
}

// IsRetryable reports whether err may be retried automatically. An error that
// is not an *Error is never retried: its cause is unknown.
func IsRetryable(err error) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Retryable
	}
	return false
}

// ── the reply envelope ─────────────────────────────────────────────────────

// Reply is the envelope every request/reply endpoint answers with: the result,
// or an error carrying a stable code.
//
// It lives here rather than in each service because both ends have to agree on
// it, and two structs that merely look alike in two repositories are two
// structs that will eventually differ by a json tag. That is precisely the
// drift platform-contracts exists to prevent (PC-01).
//
// A failure is a value in the reply, not a transport-level error: NATS
// request/reply has no error channel, and a service that answers a bad request
// with silence turns a clear refusal into a caller's timeout.
type Reply[T any] struct {
	Result *T     `json:"result,omitempty"`
	Error  *Error `json:"error,omitempty"`
}

// Ok wraps a result.
func Ok[T any](v T) Reply[T] { return Reply[T]{Result: &v} }

// Fail wraps an error.
func Fail[T any](e *Error) Reply[T] { return Reply[T]{Error: e} }

// Unpack returns the result or the error.
//
// An envelope carrying neither is itself a failure: it means the responder
// answered with something this contract does not describe, and treating that
// as an empty success would hand the caller a zero value it would go on to use.
func (r Reply[T]) Unpack() (T, error) {
	var zero T
	if r.Error != nil {
		return zero, r.Error
	}
	if r.Result == nil {
		return zero, New(CodeInternal, "reply carried neither a result nor an error")
	}
	return *r.Result, nil
}

// ── reasons ────────────────────────────────────────────────────────────────

// DetailReason is the Details key carrying a stable, machine-readable reason.
//
// A Code says what class of failure this is; a reason says which one. Several
// quite different refusals share CodeFailedPrecondition — a balance that cannot
// cover a price, a hold that was already settled — and a caller that has to
// tell them apart would otherwise match on the message text. Text is not a
// contract: it gets reworded, translated, or has an id appended to it, and the
// caller breaks silently.
//
// Each service defines its own reason constants in its own contract package, so
// the set of reasons a caller must handle is visible in the same file as the
// calls that produce them.
const DetailReason = "reason"

// WithReason returns a copy carrying a machine-readable reason.
func (e *Error) WithReason(reason string) *Error { return e.WithDetail(DetailReason, reason) }

// Reason reports the machine-readable reason carried by err, or "" when there
// is none.
func Reason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Details[DetailReason]
	}
	return ""
}
