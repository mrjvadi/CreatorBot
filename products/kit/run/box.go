package run

import (
	"log/slog"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/products/kit/secretbox"
)

// OpenBox reads the sealing key from the environment variable env. A
// malformed key is final; a missing one only means pairing keys cannot be
// stored, which is logged.
func OpenBox(log *slog.Logger, env string) (*secretbox.Box, error) {
	box, err := secretbox.FromEnv(env)
	if err != nil {
		return nil, Failf(productv1.ExitConfigInvalid, "configuration: %s is set but is not a 64-character hex key", env)
	}
	if !box.Available() {
		log.Warn(env + " is not set: other bots cannot be connected (pairing keys cannot be stored)")
	}
	return box, nil
}
