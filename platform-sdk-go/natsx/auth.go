package natsx

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
)

// Environment variables that carry a service's NATS identity. They are written
// by the platform-nats tool, one set per role.
const (
	EnvNKeySeed     = "NATS_NKEY_SEED"
	EnvNKeySeedFile = "NATS_NKEY_SEED_FILE"
	EnvInboxPrefix  = "NATS_INBOX_PREFIX"
)

// WithNATSOptions adds raw nats.go options to the dial, after the defaults, so
// they can override them.
//
// It only has an effect on Connect; New wraps a connection that is already up.
func WithNATSOptions(opts ...nats.Option) Option {
	return func(c *Conn) { c.dialOpts = append(c.dialOpts, opts...) }
}

// ErrAuthConfig marks a Connect failure caused by this process's own NATS
// identity settings (a malformed seed, a bad inbox prefix), as opposed to a
// server that cannot be reached. The first will not fix itself on restart, so
// a caller can treat it as final; the second is worth retrying.
var ErrAuthConfig = errors.New("natsx: invalid NATS auth configuration")

// WithEnvAuth authenticates the connection from the environment (see
// AuthFromEnv). A bad value makes Connect fail: a service that was meant to
// have an identity and does not must not start, rather than start and be
// refused on every call.
func WithEnvAuth() Option {
	return func(c *Conn) {
		opts, err := AuthFromEnv()
		if err != nil {
			c.setupErr = errors.Join(ErrAuthConfig, err)
			return
		}
		c.dialOpts = append(c.dialOpts, opts...)
	}
}

// AuthFromEnv builds the dial options for this process's NATS identity.
//
// NATS_NKEY_SEED (the seed itself) or NATS_NKEY_SEED_FILE (a path to it) names
// the role's NKey; NATS_INBOX_PREFIX, e.g. "_INBOX.creator", moves this
// process's reply subjects under a prefix only its role may read. With none of
// them set it returns no options, which is the unauthenticated connection of
// before: a closed server refuses it, so the server stays the side that fails
// closed.
//
// The seed is a private key. No error returned here contains it, nor anything
// derived from it.
func AuthFromEnv() ([]nats.Option, error) {
	var opts []nats.Option

	seed, err := seedFromEnv()
	if err != nil {
		return nil, err
	}
	if seed != "" {
		opt, err := nkeyOption(seed)
		if err != nil {
			return nil, err
		}
		opts = append(opts, opt)
	}

	if prefix := os.Getenv(EnvInboxPrefix); prefix != "" {
		if err := validateInboxPrefix(prefix); err != nil {
			return nil, err
		}
		opts = append(opts, nats.CustomInboxPrefix(prefix))
	}
	return opts, nil
}

func seedFromEnv() (string, error) {
	inline := strings.TrimSpace(os.Getenv(EnvNKeySeed))
	file := os.Getenv(EnvNKeySeedFile)
	switch {
	case inline != "" && file != "":
		return "", fmt.Errorf("%s and %s are both set; use one", EnvNKeySeed, EnvNKeySeedFile)
	case inline != "":
		return inline, nil
	case file != "":
		raw, err := os.ReadFile(file)
		if err != nil {
			// The path is not a secret; the file's content is, and is not in
			// the error os returns.
			return "", fmt.Errorf("reading %s: %w", EnvNKeySeedFile, err)
		}
		seed := strings.TrimSpace(string(raw))
		if seed == "" {
			return "", fmt.Errorf("%s points at an empty file", EnvNKeySeedFile)
		}
		return seed, nil
	}
	return "", nil
}

func nkeyOption(seed string) (nats.Option, error) {
	kp, err := nkeys.FromSeed([]byte(seed))
	if err != nil {
		return nil, errors.New("the NATS NKey seed is malformed")
	}
	pub, err := kp.PublicKey()
	if err != nil || !nkeys.IsValidPublicUserKey(pub) {
		return nil, errors.New("the NATS NKey seed is not a user seed")
	}
	return nats.Nkey(pub, kp.Sign), nil
}

// validateInboxPrefix keeps the prefix a plain literal under _INBOX. A
// wildcard or a space in it would make the reply subjects something the
// permission lists cannot describe.
func validateInboxPrefix(p string) error {
	if !strings.HasPrefix(p, "_INBOX.") || len(p) == len("_INBOX.") {
		return fmt.Errorf("%s must start with _INBOX. and name a role", EnvInboxPrefix)
	}
	if strings.ContainsAny(p, "*> \t\r\n") || strings.HasSuffix(p, ".") || strings.Contains(p, "..") {
		return fmt.Errorf("%s must be a literal subject without wildcards, spaces or empty tokens", EnvInboxPrefix)
	}
	return nil
}
