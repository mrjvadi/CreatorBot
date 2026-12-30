// Package run is the process wiring every product repeats: configuration from
// product/v1, the health endpoint, Telegram, Redis, NATS, the admin server,
// background loops and a graceful stop. Each piece is small and used on its
// own; Main only strings them together in the order the contract needs.
package run

import (
	"errors"
	"fmt"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// Exit is an error that carries the process exit code the platform reads: a
// final code (ExitConfigInvalid, ExitUnsupported) tells agentmanager not to
// retry, ExitFailure that a retry may help.
type Exit struct {
	Code int
	Err  error
}

func (e *Exit) Error() string { return e.Err.Error() }

// Unwrap exposes the cause to errors.Is and errors.As.
func (e *Exit) Unwrap() error { return e.Err }

// Fail wraps err with the exit code the process must end with.
func Fail(code int, err error) error { return &Exit{Code: code, Err: err} }

// Failf is Fail with a formatted message.
func Failf(code int, format string, args ...any) error {
	return &Exit{Code: code, Err: fmt.Errorf(format, args...)}
}

// Code is the exit code for err: nil is ExitOK, an Exit its own code, anything
// else ExitFailure.
func Code(err error) int {
	var e *Exit
	switch {
	case err == nil:
		return productv1.ExitOK
	case errors.As(err, &e):
		return e.Code
	}
	return productv1.ExitFailure
}
