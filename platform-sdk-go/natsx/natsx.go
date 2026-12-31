// Package natsx is the ecosystem's NATS transport: the bytes-to-structs layer
// every service uses, on both sides of a request.
//
// It lives in the SDK rather than in each service because the two halves have
// to agree. A responder that answers with errorsv1.Reply and a caller that
// decodes something subtly different is a bug nobody sees until a refusal comes
// back looking like a success. Here there is one definition of the envelope,
// one decision about what a timeout means, and one set of reconnect settings.
//
// It is deliberately thin. Handlers take a decoded request and return a decoded
// reply; everything this package does is turn bytes into those and back.
// Keeping the two apart is what lets the part of a service with the money
// decisions in it be tested without a broker (G-45).
package natsx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"
)

// DefaultTimeout bounds a request that arrives with no deadline of its own.
//
// A request with no timeout at all is not patience, it is a goroutine that
// never returns and a user staring at a screen. Every call here gets a bound,
// whether or not the caller remembered to set one.
const DefaultTimeout = 5 * time.Second

// Conn wraps a NATS connection.
type Conn struct {
	nc      *nats.Conn
	log     *slog.Logger
	timeout time.Duration

	// signer and registry are this process's per-service or per-instance
	// identity and the public keys it trusts (identity.go). replay remembers
	// delivered nonces so a captured envelope cannot be sent twice.
	signer   *identity.Signer
	registry identity.Registry
	replay   *identity.ReplayCache

	// dialOpts and setupErr only matter to Connect: they shape the dial, which
	// has already happened by the time New wraps a ready connection.
	dialOpts []nats.Option
	setupErr error
}

// Option configures a connection.
type Option func(*Conn)

// WithTimeout sets the default request timeout for calls made on this
// connection that carry no deadline of their own.
func WithTimeout(d time.Duration) Option {
	return func(c *Conn) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// Connect dials NATS.
//
// The reconnect settings matter more than they look. A service that gives up
// after a few attempts and exits turns a brief broker restart into an outage
// that needs an operator; one that retries forever rides it out. Nothing is
// lost by waiting, because a request that could not be delivered simply times
// out at the caller, which is a case every caller already handles.
func Connect(url, name string, log *slog.Logger, opts ...Option) (*Conn, error) {
	// Options are applied to the wrapper first so that the ones that shape the
	// dial (credentials, inbox prefix) are known before connecting: NATS takes
	// them at connect time, and a connection that has already been refused for
	// lack of credentials cannot be repaired afterwards.
	c := &Conn{log: log, timeout: DefaultTimeout}
	for _, opt := range opts {
		opt(c)
	}
	if c.setupErr != nil {
		return nil, fmt.Errorf("natsx: connect: %w", c.setupErr)
	}

	dial := append([]nats.Option{
		nats.Name(name),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2 * time.Second),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Error("nats disconnected", "err", err)
		}),
		nats.ReconnectHandler(func(c *nats.Conn) {
			log.Info("nats reconnected", "url", c.ConnectedUrl())
		}),
		nats.ErrorHandler(asyncErrorHandler(log)),
	}, c.dialOpts...)

	nc, err := nats.Connect(url, dial...)
	if err != nil {
		return nil, fmt.Errorf("natsx: connect: %w", err)
	}
	c.nc = nc
	return c, nil
}

// asyncErrorHandler logs errors the server reports after the call that caused
// them has already returned.
//
// This is where a permission violation shows up: publishing to a subject the
// role may not use is not an error from Publish, the server refuses it later
// and the request simply times out. Without a handler that looks exactly like
// a slow service. Only the error and the subject are logged, never a payload.
func asyncErrorHandler(log *slog.Logger) nats.ErrHandler {
	return func(_ *nats.Conn, sub *nats.Subscription, err error) {
		if sub != nil {
			log.Warn("nats async error", "subject", sub.Subject, "err", err)
			return
		}
		log.Warn("nats async error", "err", err)
	}
}

// New wraps an existing NATS connection, for tests and for a process that owns
// its own connection lifecycle.
func New(nc *nats.Conn, log *slog.Logger, opts ...Option) *Conn {
	c := &Conn{nc: nc, log: log, timeout: DefaultTimeout}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Close drains and closes the connection.
//
// Drain rather than Close: it stops accepting new requests but finishes the
// ones already in flight. A payment cut off midway through would leave a caller
// not knowing whether it landed, and having to find out is exactly the
// situation idempotency keys exist to make survivable — but not needing to is
// better.
func (c *Conn) Close() {
	if err := c.nc.Drain(); err != nil {
		c.log.Error("nats drain", "err", err)
	}
}

// IsConnected reports whether the connection is currently up, for health.
func (c *Conn) IsConnected() bool { return c.nc.IsConnected() }

// Raw is the underlying connection, for code that speaks its own envelope on
// the bus (products/kit/link signs every message itself).
func (c *Conn) Raw() *nats.Conn { return c.nc }

// Publish sends a message with no reply expected.
func (c *Conn) Publish(_ context.Context, subject string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("natsx: marshal %s: %w", subject, err)
	}
	if data, err = c.sign(subject, data); err != nil {
		return err
	}
	if err := c.nc.Publish(subject, data); err != nil {
		return fmt.Errorf("natsx: publish %s: %w", subject, err)
	}
	return nil
}

// Subscribe receives verified events: an unsigned, forged, replayed or
// mis-claimed delivery never reaches the handler, and the verified signer
// is in the handler context (LAW-SECCLOSE-01/02).
func (c *Conn) Subscribe(subject string, h func(ctx context.Context, body []byte)) error {
	_, err := c.nc.Subscribe(subject, func(msg *nats.Msg) {
		ctx, body, err := c.VerifyDelivery(context.Background(), msg.Subject, msg.Data)
		if err != nil {
			c.log.Warn("natsx: refused event", "subject", msg.Subject, "err", err)
			return
		}
		h(ctx, body)
	})
	return err
}

// ── answering ──────────────────────────────────────────────────────────────

// Handler answers one request. It receives the raw body and returns the reply
// to encode.
type Handler func(ctx context.Context, body []byte) (any, error)

// QueueRespond registers a handler on a subject within a queue group, so that
// several instances share the load and each request is answered once.
//
// A handler that returns an error still gets a reply sent: a caller waiting on
// request-reply would otherwise sit until its timeout, turning a clear refusal
// into an ambiguous one. The error goes back as a generic message — the detail
// is logged here rather than handed to whoever asked, because a caller that
// failed authorization should not be told why (G-35).
func (c *Conn) QueueRespond(subject, queue string, h Handler) error {
	_, err := c.nc.QueueSubscribe(subject, queue, func(msg *nats.Msg) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		body, signer, err := c.verify(subject, msg.Data)
		if err != nil {
			// Unsigned, forged, replayed or mis-claimed: the handler never
			// runs and the refusal says nothing about which check failed.
			c.log.Warn("delivery refused", "subject", subject, "err", err)
			c.respond(msg, errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodeUnauthenticated, "unauthenticated")))
			return
		}
		reply, err := h(signerContext(ctx, signer), body)
		if err != nil {
			c.log.Error("handler failed", "subject", subject, "err", err)
			c.respond(msg, errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodeInternal, "internal error")))
			return
		}
		c.respond(msg, reply)
	})
	if err != nil {
		return fmt.Errorf("natsx: subscribe %s: %w", subject, err)
	}

	// Wait for the server to acknowledge the subscription before saying this
	// subject is served. NATS buffers the SUB and sends it asynchronously, so
	// without this a service can finish starting up, log "serving", and still
	// answer "no responders" to the first requests that arrive — which the
	// caller correctly reads as "nobody is listening" and retries against a
	// service that is, in fact, right there.
	if err := c.nc.Flush(); err != nil {
		return fmt.Errorf("natsx: registering %s: %w", subject, err)
	}
	return nil
}

func (c *Conn) respond(msg *nats.Msg, payload any) {
	if msg.Reply == "" {
		return
	}
	data, err := json.Marshal(payload)
	if err != nil {
		c.log.Error("marshal reply", "subject", msg.Subject, "err", err)
		return
	}
	if data, err = c.sign(identity.ReplySubject(msg.Subject), data); err != nil {
		c.log.Error("sign reply", "subject", msg.Subject, "err", err)
		return
	}
	if err := msg.Respond(data); err != nil {
		c.log.Error("respond", "subject", msg.Subject, "err", err)
	}
}

// ── asking ─────────────────────────────────────────────────────────────────

// Request sends req on subject and decodes the reply envelope.
//
// It is a function rather than a method because Go methods cannot take type
// parameters.
//
// # What the failures mean, and why they are not the same failure
//
// The two transport failures look alike and call for opposite behaviour:
//
//   - No responders: nobody was subscribed, so the request certainly did not
//     arrive. Retrying is safe regardless of whether the operation is
//     idempotent, so it comes back as CodeUnavailable, which errorsv1 marks
//     retryable.
//   - Timeout: the request may well have arrived and been carried out; the
//     answer is what went missing. Retrying is safe only when the operation is
//     idempotent, which only the caller knows. It comes back as
//     CodeDeadlineExceeded, which errorsv1 deliberately does not mark
//     retryable.
//
// Collapsing these two into one "the call failed" is how a caller ends up
// either retrying a charge that already went through, or refusing to retry one
// that never left the building.
// RequestRaw is Request for callers that already hold the encoded body:
// the delivery is signed and the reply verified the same way.
func (c *Conn) RequestRaw(ctx context.Context, subject string, data []byte) ([]byte, error) {
	signed, err := c.sign(subject, data)
	if err != nil {
		return nil, err
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	msg, err := c.nc.RequestWithContext(ctx, subject, signed)
	if err != nil {
		return nil, err
	}
	replyData, _, err := c.verify(identity.ReplySubject(subject), msg.Data)
	if err != nil {
		return nil, errorsv1.Wrap(errorsv1.CodeUnauthenticated, "reply from "+subject+" refused", err)
	}
	return replyData, nil
}

func Request[Req any, Res any](ctx context.Context, c *Conn, subject string, req Req) (Res, error) {
	var zero Res

	data, err := json.Marshal(req)
	if err != nil {
		return zero, fmt.Errorf("natsx: marshal %s: %w", subject, err)
	}
	if data, err = c.sign(subject, data); err != nil {
		return zero, err
	}

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	msg, err := c.nc.RequestWithContext(ctx, subject, data)
	if err != nil {
		return zero, transportError(subject, err)
	}
	replyData, _, err := c.verify(identity.ReplySubject(subject), msg.Data)
	if err != nil {
		return zero, errorsv1.Wrap(errorsv1.CodeUnauthenticated, "reply from "+subject+" refused", err)
	}
	msg.Data = replyData

	var reply errorsv1.Reply[Res]
	if err := json.Unmarshal(msg.Data, &reply); err != nil {
		// A reply that cannot be decoded is not a successful call with an empty
		// result. Saying so is the difference between noticing a contract
		// mismatch and silently acting on a zero value.
		return zero, errorsv1.Wrap(errorsv1.CodeInternal,
			"reply from "+subject+" could not be decoded", err)
	}
	return reply.Unpack()
}

func transportError(subject string, err error) error {
	switch {
	case errors.Is(err, nats.ErrNoResponders):
		return errorsv1.Wrap(errorsv1.CodeUnavailable,
			"nobody is serving "+subject, err)
	case errors.Is(err, nats.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return errorsv1.Wrap(errorsv1.CodeDeadlineExceeded,
			"no reply from "+subject+" before the deadline; it may or may not have been carried out", err)
	case errors.Is(err, context.Canceled):
		return errorsv1.Wrap(errorsv1.CodeDeadlineExceeded,
			"the call to "+subject+" was cancelled; it may or may not have been carried out", err)
	default:
		return errorsv1.Wrap(errorsv1.CodeUnavailable, "calling "+subject, err)
	}
}

// Decode unmarshals a request body, turning a malformed message into an error
// the caller can see rather than a panic.
func Decode[T any](body []byte) (T, error) {
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		return v, fmt.Errorf("natsx: decode: %w", err)
	}
	return v, nil
}
