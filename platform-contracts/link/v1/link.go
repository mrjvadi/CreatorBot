// Package linkv1 is how two bots of one customer talk to each other over the
// bus (the ممبر bot answering "is this user in that channel?" for an uploader
// or a guardian).
//
//	producer:       a consumer product (Request)
//	consumers:      the provider product, e.g. ممبر (Request.Verify, Reply.Sign)
//	kind:           query (request/reply, one answer or none)
//	version:        v1 (the "v" field and the "svc.v1.link" prefix)
//	timeout:        1.5 s on the client; the provider need not answer late
//	retry:          safe: every v1 op is a read, or idempotent by an id in the body
//	idempotency:    none stored; no replay store, see "Replay" below
//	authorization:  holding the pairing key (a secret shared by exactly two bots)
//	correlation:    Request.Nonce, repeated in the Reply
//
// # Why a MAC and not the bus
//
// Every product container shares ONE bus identity, so the bus cannot tell one
// customer's bot from another's: any container may publish on any link subject.
// What separates them is the pairing key. Every message carries an
// HMAC-SHA256 under it; a message that fails verification gets no answer at all
// (the caller of Verify logs the reason locally and stays silent), so a prober
// learns nothing about addresses, ops or keys.
//
// # Addresses and subjects
//
// An address names a bot instance without being secret: 26 lower-case base32
// characters. The subject is "svc.v1.link.<address>.<op>" where the op has its
// dots written as dashes (a subject token cannot hold a dot). The subject only
// routes; the MAC covers the same address and op, and Verify refuses a message
// whose subject disagrees with them.
//
// # Replay
//
// A captured request can be sent again within the skew window. That is
// accepted on purpose: every v1 op is a read or idempotent, and the attacker
// must already hold a container on the bus. A future write op must carry an
// id in its body and be idempotent by it.
package linkv1

import (
	"errors"
	"time"
)

// Subjects.
const (
	// SubjPrefix starts every link subject.
	SubjPrefix = "svc.v1.link"
	// SubjAll is the permission pattern of the product role: any address, any
	// op. A subscriber must use the queue SubjQueue.
	SubjAll = SubjPrefix + ".*.*"
	// SubjQueue is the queue group every link responder joins.
	SubjQueue = "link"
)

// Wire version.
const Version = 1

// Limits.
const (
	// MaxBody is the largest body, in bytes before base64.
	MaxBody = 64 * 1024
	// MaxWire is the largest encoded message a decoder reads.
	MaxWire = 128 * 1024
	// MaxSkew is how far a message's time may be from the verifier's clock.
	MaxSkew = 2 * time.Minute
	// MaxUsername is Telegram's limit for a bot username.
	MaxUsername = 32
	// MaxCode bounds Reply.Code, a short machine word.
	MaxCode = 64
	// MaxOp bounds an op name.
	MaxOp = 32
	// NonceSize and MACSize are in bytes.
	NonceSize = 16
	MACSize   = 32
	// KeySize is the pairing key size in bytes.
	KeySize = 32
	// AddressLen is the length of an address.
	AddressLen = 26
)

// Errors a verifier tells apart for its own log. They must never be sent to
// the other side.
var (
	// ErrMalformed is a message that is not a well-formed v1 message.
	ErrMalformed = errors.New("linkv1: malformed message")
	// ErrTooLarge is a body or message over its limit.
	ErrTooLarge = errors.New("linkv1: message too large")
	// ErrWrongTarget is a request not addressed to this bot, or whose subject
	// disagrees with the signed address and op.
	ErrWrongTarget = errors.New("linkv1: not addressed to this bot")
	// ErrBadMAC is a failed authentication.
	ErrBadMAC = errors.New("linkv1: authentication failed")
	// ErrSkew is a message whose time is outside MaxSkew.
	ErrSkew = errors.New("linkv1: clock skew too large")
	// ErrNonceMismatch is a reply to some other request.
	ErrNonceMismatch = errors.New("linkv1: reply is for another request")
	// ErrBadBody is a body that does not fit the op.
	ErrBadBody = errors.New("linkv1: invalid body")
)
