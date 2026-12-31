package run

import (
	"context"
	"fmt"
	"log/slog"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// OpenRedis connects to the instance's Redis under the key namespace ns. An
// instance without a Redis URL is a configuration error: the product asked
// for Redis by calling this.
func OpenRedis(ctx context.Context, inst productv1.Instance, ns string) (*redisx.Client, error) {
	if inst.RedisURL == "" {
		return nil, Failf(productv1.ExitConfigInvalid, "configuration: %s is required", productv1.EnvRedisURL)
	}
	rdb, err := redisx.Open(ctx, inst.RedisURL, ns)
	if err != nil {
		return nil, fmt.Errorf("redis: %w", err)
	}
	return rdb, nil
}

func natsName(product string, inst productv1.Instance) string { return product + "/" + inst.InstanceID }

// RequireNATS connects to the platform bus; a missing URL is a configuration
// error and an unreachable bus a failure.
func RequireNATS(inst productv1.Instance, product string, log *slog.Logger) (*natsx.Conn, error) {
	if inst.NATSURL == "" {
		return nil, Failf(productv1.ExitConfigInvalid, "configuration: %s is required", productv1.EnvNATSURL)
	}
	conn, err := natsx.Connect(inst.NATSURL, natsName(product, inst), log, natsx.WithEnvAuth(), natsx.WithEnvIdentity())
	if err != nil {
		return nil, fmt.Errorf("nats: %w", err)
	}
	// The provisioned identity must be this instance, never another one
	// (LAW-SECCLOSE-01).
	if conn.SignerID() != inst.InstanceID {
		conn.Close()
		return nil, Failf(productv1.ExitConfigInvalid, "configuration: identity %q is not instance %q", conn.SignerID(), inst.InstanceID)
	}
	return conn, nil
}

// OptionalNATS is for a product that works without the bus: no URL, or a bus
// that cannot be reached, gives a nil connection and a log line, never an
// error. The returned close func is always safe to call.
func OptionalNATS(inst productv1.Instance, product string, log *slog.Logger) (*natsx.Conn, func()) {
	if inst.NATSURL == "" {
		return nil, func() {}
	}
	conn, err := natsx.Connect(inst.NATSURL, natsName(product, inst), log, natsx.WithEnvAuth(), natsx.WithEnvIdentity())
	if err != nil {
		log.Warn("nats: continuing without the bus", "err", err)
		return nil, func() {}
	}
	if conn.SignerID() != inst.InstanceID {
		log.Warn("nats: identity is not this instance; continuing without the bus", "signer", conn.SignerID(), "instance", inst.InstanceID)
		conn.Close()
		return nil, func() {}
	}
	return conn, conn.Close
}
