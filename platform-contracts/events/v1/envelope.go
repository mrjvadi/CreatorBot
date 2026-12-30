// Package eventsv1 defines the envelope that wraps every message crossing a
// service boundary in the ecosystem. See rules PC-06.
//
// The envelope is the widest thing the protected domains (antispam, baseProg)
// may adopt — see AS-03 and BP-00. Nothing domain-specific belongs here.
//
// This package has no dependency outside the standard library and performs no
// I/O.
package eventsv1

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// Kind separates the three message roles. A subject has exactly one kind; a
// subject that is both a command and an event is a design error (G-11).
type Kind string

const (
	// KindEvent is a fact that already happened. It cannot be rejected and is
	// named in the past tense.
	KindEvent Kind = "event"

	// KindCommand is an intent. It may be rejected.
	KindCommand Kind = "command"

	// KindQuery is a read of state. It has no side effect.
	KindQuery Kind = "query"
)

// Envelope wraps a payload with the metadata every consumer can rely on,
// whatever the domain.
type Envelope struct {
	// ID uniquely identifies this message. A consumer uses it to deduplicate.
	ID string `json:"id"`

	// Subject is the NATS subject this message was published on, carried
	// inside the payload as well so that a stored message stays self-describing.
	Subject string `json:"subject"`

	Kind Kind `json:"kind"`

	// Version is the contract version of Payload, e.g. "v1". It matches the
	// version segment of Subject.
	Version string `json:"version"`

	// Producer is the service identity that emitted this message.
	Producer string `json:"producer"`

	// OccurredAt is when the fact happened — not when it was published. For a
	// command or query it is when the intent was formed.
	OccurredAt time.Time `json:"occurred_at"`

	// CorrelationID ties every message belonging to one logical operation
	// together, across any number of services. It is generated once at the
	// edge and copied, never regenerated.
	CorrelationID string `json:"correlation_id"`

	// CausationID is the ID of the message that directly caused this one. It
	// is empty for a message originated at the edge.
	CausationID string `json:"causation_id,omitempty"`

	// TraceID links the message to a distributed trace, when tracing is on.
	TraceID string `json:"trace_id,omitempty"`

	// IdempotencyKey is required on a command that mutates state. Replaying a
	// command with the same key must not apply the effect twice (SDK-04).
	IdempotencyKey string `json:"idempotency_key,omitempty"`

	// Payload is the domain-specific body, left opaque here on purpose.
	Payload json.RawMessage `json:"payload"`
}

// New builds an envelope around payload, generating ID and, when correlation
// is empty, a fresh CorrelationID.
func New(kind Kind, subject, version, producer string, payload any) (*Envelope, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal payload: %w", err)
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	corr, err := newID()
	if err != nil {
		return nil, err
	}
	return &Envelope{
		ID:            id,
		Subject:       subject,
		Kind:          kind,
		Version:       version,
		Producer:      producer,
		OccurredAt:    time.Now().UTC(),
		CorrelationID: corr,
		Payload:       body,
	}, nil
}

// Follow builds an envelope caused by e: the correlation is inherited and the
// causation points back at e. This is how a chain stays traceable end to end.
func (e *Envelope) Follow(kind Kind, subject, version, producer string, payload any) (*Envelope, error) {
	next, err := New(kind, subject, version, producer, payload)
	if err != nil {
		return nil, err
	}
	next.CorrelationID = e.CorrelationID
	next.CausationID = e.ID
	next.TraceID = e.TraceID
	return next, nil
}

// Decode unmarshals the payload into v.
func (e *Envelope) Decode(v any) error {
	if len(e.Payload) == 0 {
		return fmt.Errorf("envelope %s: empty payload", e.ID)
	}
	return json.Unmarshal(e.Payload, v)
}

// Validate reports whether the envelope carries the metadata every consumer
// needs. A message failing this must not be published.
func (e *Envelope) Validate() error {
	switch {
	case e.ID == "":
		return fmt.Errorf("envelope: id is required")
	case e.Subject == "":
		return fmt.Errorf("envelope %s: subject is required", e.ID)
	case e.Kind != KindEvent && e.Kind != KindCommand && e.Kind != KindQuery:
		return fmt.Errorf("envelope %s: unknown kind %q", e.ID, e.Kind)
	case e.Version == "":
		return fmt.Errorf("envelope %s: version is required", e.ID)
	case e.Producer == "":
		return fmt.Errorf("envelope %s: producer is required", e.ID)
	case e.OccurredAt.IsZero():
		return fmt.Errorf("envelope %s: occurred_at is required", e.ID)
	case e.CorrelationID == "":
		return fmt.Errorf("envelope %s: correlation_id is required", e.ID)
	case e.Kind == KindCommand && e.IdempotencyKey == "":
		return fmt.Errorf("envelope %s: a command requires an idempotency_key", e.ID)
	}
	return nil
}

// newID returns a random 128-bit identifier in hex. Kept dependency-free on
// purpose: this package must not pull in a UUID library (PC-01).
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// NewID exposes identifier generation for callers that need a correlation or
// idempotency key before an envelope exists.
func NewID() (string, error) { return newID() }
