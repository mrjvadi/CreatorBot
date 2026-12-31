package natsx

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

// Identity wiring (LAW-SECCLOSE-01, LAW-SECCLOSE-02). A connection that
// carries an identity signs every request, reply and event with its own
// per-service or per-instance key, and a connection that carries the public
// key registry refuses every unsigned, forged, replayed or mis-claimed
// delivery before the handler runs. The verified signer is put in the
// handler context; identity fields inside the payload are claims that must
// match it.
//
// WithEnvIdentity is the normal path: the process's own key and the registry
// come from the environment (identity.LoadSignerFromEnv and
// LoadRegistryFromEnv) and a missing or half-set identity fails the connect,
// so a service that was meant to have an identity never starts without one
// and never falls back to a shared secret.

// WithIdentity sets this connection's signer and trusted registry.
func WithIdentity(signer *identity.Signer, reg identity.Registry) Option {
	return func(c *Conn) {
		c.signer = signer
		c.registry = reg
		if c.replay == nil {
			c.replay = identity.NewReplayCache()
		}
	}
}

// WithEnvIdentity loads the identity from the environment, failing closed.
func WithEnvIdentity() Option {
	return func(c *Conn) {
		signer, err := identity.LoadSignerFromEnv()
		if err != nil {
			c.setupErr = err
			return
		}
		reg, err := identity.LoadRegistryFromEnv()
		if err != nil {
			c.setupErr = err
			return
		}
		if _, ok := reg[signer.ID]; !ok {
			c.setupErr = fmt.Errorf("%w: registry does not list this identity %q",
				identity.ErrNotConfigured, signer.ID)
			return
		}
		WithIdentity(signer, reg)(c)
	}
}

// SignerID is this connection's identity id, or "" without one.
func (c *Conn) SignerID() string {
	if c.signer == nil {
		return ""
	}
	return c.signer.ID
}

// sign wraps data for subject when this connection has an identity. Without
// one the bytes go as they are: a responder with a registry will refuse
// them, which is the fail-closed side that matters.
func (c *Conn) sign(subject string, data []byte) ([]byte, error) {
	if c.signer == nil {
		return data, nil
	}
	env, err := c.signer.Sign(subject, data, identity.DefaultTTL, time.Now())
	if err != nil {
		return nil, fmt.Errorf("natsx: sign %s: %w", subject, err)
	}
	return json.Marshal(env)
}

// verify unwraps a delivery when this connection has a registry. It returns
// the payload and the verified signer. Without a registry the delivery is
// returned as-is with no signer (local tests and dev-only wiring); every
// production responder is built with WithEnvIdentity and so has one.
func (c *Conn) verify(subject string, data []byte) ([]byte, string, error) {
	if c.registry == nil {
		return data, "", nil
	}
	var env identity.Envelope
	if err := json.Unmarshal(data, &env); err != nil || env.Version == 0 {
		return nil, "", fmt.Errorf("natsx: unsigned delivery on %s refused", subject)
	}
	signer, err := identity.Verify(c.registry, subject, env, c.replay, time.Now())
	if err != nil {
		return nil, "", fmt.Errorf("natsx: delivery on %s refused: %w", subject, err)
	}
	if err := identity.CheckClaim(signer, env.Payload); err != nil {
		return nil, "", fmt.Errorf("natsx: delivery on %s refused: %w", subject, err)
	}
	return env.Payload, signer, nil
}

// signerContext puts the verified signer where handlers and authorizers read
// it (identity.SignerOf).
func signerContext(ctx context.Context, signer string) context.Context {
	if signer == "" {
		return ctx
	}
	return identity.WithSigner(ctx, signer)
}

// VerifyDelivery unwraps one raw delivery for code that owns its own
// subscription (a long chat, a currency quote). Same refusal rules as
// QueueRespond; the returned context carries the verified signer.
func (c *Conn) VerifyDelivery(ctx context.Context, subject string, data []byte) (context.Context, []byte, error) {
	body, signer, err := c.verify(subject, data)
	if err != nil {
		return ctx, nil, err
	}
	return signerContext(ctx, signer), body, nil
}

// SignDelivery wraps one raw payload for code that owns its own request or
// reply. ReplySubject marks a reply so it cannot be reflected as a request.
func (c *Conn) SignDelivery(subject string, data []byte) ([]byte, error) {
	return c.sign(subject, data)
}
