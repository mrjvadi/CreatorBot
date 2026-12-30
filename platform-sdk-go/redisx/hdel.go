package redisx

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
)

var scriptHDel = redis.NewScript(`return redis.call('HDEL', KEYS[1], unpack(ARGV))`)

// HDel removes fields from a hash. Missing fields are ignored.
func (c *Client) HDel(ctx context.Context, key string, fields ...string) error {
	if len(fields) == 0 {
		return nil
	}
	args := make([]any, len(fields))
	for i, f := range fields {
		args[i] = f
	}
	if err := scriptHDel.Run(ctx, c.rdb, []string{c.ns + key}, args...).Err(); err != nil {
		return fmt.Errorf("redisx: hdel %s: %w", key, err)
	}
	return nil
}
