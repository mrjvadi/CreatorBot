// Package link is how a customer's bots talk to each other over the shared
// bus. Every product container uses one bus identity, so the bus cannot tell
// two bots apart; instead every message carries an HMAC under a pairing key
// that only the two bots hold (platform-contracts/link/v1 is the wire).
//
// A Store keeps the pairings (keys sealed at rest), a Server answers paired
// peers, a Client asks them, and Routes gives the product panel the pairing
// endpoints the owner's browser drives. A message that is not verified gets no
// answer at all, so nobody learns what is paired.
package link

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// Role is which side of a pairing this bot is.
type Role string

// The two sides. The provider makes the key and answers; the consumer stores
// the key and asks.
const (
	Provider Role = "provider"
	Consumer Role = "consumer"
)

// Pair is one paired bot as this bot knows it. It never carries a key.
type Pair struct {
	Address     string // the peer's linkv1 address
	Product     string // the peer's product slug
	Username    string // the peer's current @username without @, refreshed by every verified message
	Label       string // the owner's name for it
	Role        Role   // this bot's role in the pairing
	KeyID       uint16 // the key in use
	Rotating    bool   // a new key waits for Confirm; the old one still works
	ConnectedAt *time.Time
	LastSeenAt  *time.Time
	LastError   string // a short machine word, empty when the last exchange worked
}

// Self is who this bot is on the bus.
type Self struct {
	Address  string
	Product  string
	Username func() string // the bot's current @username; may be nil
}

// AddressOf is the bus address of a platform instance.
func AddressOf(instanceID string) string { return linkv1.Address(instanceID) }

func (s Self) username() string {
	if s.Username == nil {
		return ""
	}
	return strings.TrimPrefix(s.Username(), "@")
}

// Bus is the part of a NATS connection this package uses; *nats.Conn is one.
type Bus interface {
	QueueSubscribe(subject, queue string, cb nats.MsgHandler) (*nats.Subscription, error)
	RequestWithContext(ctx context.Context, subject string, data []byte) (*nats.Msg, error)
}

// Typed failures of Client.Call.
var (
	// ErrNotPaired: there is no pairing with that address.
	ErrNotPaired = errors.New("link: not paired with that bot")
	// ErrNoAnswer: the peer did not answer in time, or what came back could
	// not be verified.
	ErrNoAnswer = errors.New("link: no answer from the peer")
)

// ErrRefused is the peer's own "no", with its short machine code.
type ErrRefused struct{ Code string }

func (e ErrRefused) Error() string { return "link: the peer refused: " + e.Code }

// CodedError is what a Handler returns to refuse with a code the caller can
// act on. Anything else a handler returns is answered as "internal".
type CodedError struct {
	Code string
	msg  string
}

func (e *CodedError) Error() string { return e.Code + ": " + e.msg }

// Errorf makes a CodedError. code is a short lower-case word (at most
// linkv1.MaxCode bytes); the message is for this bot's log, never sent.
func Errorf(code, format string, args ...any) error {
	if len(code) > linkv1.MaxCode {
		code = code[:linkv1.MaxCode]
	}
	return &CodedError{Code: code, msg: fmt.Sprintf(format, args...)}
}

// Option tunes a Server or a Client; options that do not apply are ignored.
type Option func(*settings)

type settings struct {
	now         func() time.Time
	callTimeout time.Duration // Client: how long Call waits
	handlerTime time.Duration // Server: deadline of each handler
	rate        float64       // Server: requests per second per peer
	burst       int
	maxInFlight int
}

func defaults() settings {
	return settings{now: time.Now, callTimeout: 1500 * time.Millisecond, handlerTime: 1200 * time.Millisecond,
		rate: 50, burst: 100, maxInFlight: 64}
}

func build(opts []Option) settings {
	s := defaults()
	for _, o := range opts {
		o(&s)
	}
	return s
}

// WithClock replaces the wall clock (tests).
func WithClock(now func() time.Time) Option { return func(s *settings) { s.now = now } }

// WithCallTimeout sets how long Client.Call waits for an answer.
func WithCallTimeout(d time.Duration) Option { return func(s *settings) { s.callTimeout = d } }

// WithHandlerTimeout sets the deadline given to every Server handler.
func WithHandlerTimeout(d time.Duration) Option { return func(s *settings) { s.handlerTime = d } }

// WithRate sets the per-peer limit: perSecond sustained, burst at once.
func WithRate(perSecond float64, burst int) Option {
	return func(s *settings) { s.rate, s.burst = perSecond, burst }
}
