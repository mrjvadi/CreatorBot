// Package redisx is the platform's Redis (Dragonfly) client: one connection
// per service, every key under a namespace, every operation a Lua script.
//
// Why scripts for even a GET (G-22): a script is one round trip and one
// atomic unit, so a "read, decide, write" never interleaves with another
// replica's, and every operation a service performs is a named, reviewable
// thing in this file rather than an ad-hoc command in a handler.
//
// Why a namespace: the server is shared across the platform and across every
// instance of every product; the keyspace must not be (G-23). A client made
// with namespace "uploader:inst-7" cannot name a key outside it.
//
// Dragonfly speaks the Redis protocol, including EVALSHA; nothing here is
// Redis-only.
package redisx

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Client is a namespaced connection.
type Client struct {
	rdb *redis.Client
	ns  string
}

// ErrNil is returned by Get for a missing key.
var ErrNil = errors.New("redisx: no such key")

// Open connects from a redis:// URL (host, port, credentials and db in one
// place — the same shape every platform service reads), pings once so a
// wrong address fails at start, and namespaces every key under ns.
func Open(ctx context.Context, url, ns string) (*Client, error) {
	if strings.TrimSpace(ns) == "" || strings.ContainsAny(ns, " \n") {
		return nil, fmt.Errorf("redisx: a namespace is required")
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("redisx: %w", err)
	}
	opt.DialTimeout = 5 * time.Second
	opt.ReadTimeout = 3 * time.Second
	opt.WriteTimeout = 3 * time.Second
	opt.MaxRetries = 2
	rdb := redis.NewClient(opt)
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redisx: ping: %w", err)
	}
	return &Client{rdb: rdb, ns: strings.TrimSuffix(ns, ":") + ":"}, nil
}

// Close releases the connection.
func (c *Client) Close() error { return c.rdb.Close() }

// Ping reports reachability, for health checks.
func (c *Client) Ping(ctx context.Context) error { return c.rdb.Ping(ctx).Err() }

// Key returns the namespaced form of a key, for logs and inventories.
func (c *Client) Key(k string) string { return c.ns + k }

// ── scripts ────────────────────────────────────────────────────────────────
//
// Each script is the whole operation. KEYS are namespaced by the caller;
// ARGV carry values and TTLs (seconds; 0 means no expiry).

var (
	scriptGet = redis.NewScript(`return redis.call('GET', KEYS[1])`)

	// GETDEL is a native command, but it is wrapped in a script like every
	// other operation here (G-22). One atomic read-and-remove: of N concurrent
	// callers exactly one gets the value.
	scriptGetDel = redis.NewScript(`return redis.call('GETDEL', KEYS[1])`)

	scriptSet = redis.NewScript(`
		if tonumber(ARGV[2]) > 0 then
			return redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
		end
		return redis.call('SET', KEYS[1], ARGV[1])`)

	scriptDel = redis.NewScript(`return redis.call('DEL', unpack(KEYS))`)

	// INCRBY with a TTL set only when the key is new, so a counter's window
	// starts at its first hit and is never extended by later ones.
	scriptIncr = redis.NewScript(`
		local n = redis.call('INCRBY', KEYS[1], ARGV[1])
		if n == tonumber(ARGV[1]) and tonumber(ARGV[2]) > 0 then
			redis.call('EXPIRE', KEYS[1], ARGV[2])
		end
		return n`)

	// Sum of integer values across keys; missing keys count as zero.
	scriptSum = redis.NewScript(`
		local total = 0
		for i, k in ipairs(KEYS) do
			local v = redis.call('GET', k)
			if v then total = total + tonumber(v) end
		end
		return total`)

	// HSET several fields and (re)set the hash's TTL: a heartbeat.
	scriptHSet = redis.NewScript(`
		redis.call('HSET', KEYS[1], unpack(ARGV, 2))
		if tonumber(ARGV[1]) > 0 then
			redis.call('EXPIRE', KEYS[1], ARGV[1])
		end
		return 1`)

	scriptHGetAll = redis.NewScript(`return redis.call('HGETALL', KEYS[1])`)
)

// Get reads a string key, or ErrNil.
func (c *Client) Get(ctx context.Context, key string) (string, error) {
	v, err := scriptGet.Run(ctx, c.rdb, []string{c.ns + key}).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNil
	}
	if err != nil {
		return "", fmt.Errorf("redisx: get %s: %w", key, err)
	}
	s, _ := v.(string)
	return s, nil
}

// GetDel reads a key and removes it in one atomic step, or ErrNil. Of any
// number of concurrent callers exactly one receives the value: what a
// single-use token or a "confirm" state needs.
func (c *Client) GetDel(ctx context.Context, key string) (string, error) {
	v, err := scriptGetDel.Run(ctx, c.rdb, []string{c.ns + key}).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNil
	}
	if err != nil {
		return "", fmt.Errorf("redisx: getdel %s: %w", key, err)
	}
	s, _ := v.(string)
	return s, nil
}

// Set writes a string key with a TTL (0 keeps it forever).
func (c *Client) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if err := scriptSet.Run(ctx, c.rdb, []string{c.ns + key}, value, seconds(ttl)).Err(); err != nil {
		return fmt.Errorf("redisx: set %s: %w", key, err)
	}
	return nil
}

// Del removes keys.
func (c *Client) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = c.ns + k
	}
	if err := scriptDel.Run(ctx, c.rdb, full).Err(); err != nil {
		return fmt.Errorf("redisx: del: %w", err)
	}
	return nil
}

// Incr adds by to an integer key and returns the new value. The TTL is set
// only when the key is created.
func (c *Client) Incr(ctx context.Context, key string, by int64, ttl time.Duration) (int64, error) {
	n, err := scriptIncr.Run(ctx, c.rdb, []string{c.ns + key}, by, seconds(ttl)).Int64()
	if err != nil {
		return 0, fmt.Errorf("redisx: incr %s: %w", key, err)
	}
	return n, nil
}

// Sum adds the integer values of several keys; missing ones are zero.
func (c *Client) Sum(ctx context.Context, keys ...string) (int64, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = c.ns + k
	}
	n, err := scriptSum.Run(ctx, c.rdb, full).Int64()
	if err != nil {
		return 0, fmt.Errorf("redisx: sum: %w", err)
	}
	return n, nil
}

// HSet writes fields of a hash and resets its TTL: what a heartbeat does.
func (c *Client) HSet(ctx context.Context, key string, fields map[string]string, ttl time.Duration) error {
	if len(fields) == 0 {
		return nil
	}
	args := make([]any, 0, 1+2*len(fields))
	args = append(args, seconds(ttl))
	for k, v := range fields {
		args = append(args, k, v)
	}
	if err := scriptHSet.Run(ctx, c.rdb, []string{c.ns + key}, args...).Err(); err != nil {
		return fmt.Errorf("redisx: hset %s: %w", key, err)
	}
	return nil
}

// HGetAll reads a hash; a missing hash is an empty map.
func (c *Client) HGetAll(ctx context.Context, key string) (map[string]string, error) {
	v, err := scriptHGetAll.Run(ctx, c.rdb, []string{c.ns + key}).Slice()
	if err != nil {
		return nil, fmt.Errorf("redisx: hgetall %s: %w", key, err)
	}
	out := make(map[string]string, len(v)/2)
	for i := 0; i+1 < len(v); i += 2 {
		k, _ := v[i].(string)
		val, _ := v[i+1].(string)
		out[k] = val
	}
	return out, nil
}

func seconds(ttl time.Duration) int64 {
	if ttl <= 0 {
		return 0
	}
	s := int64(ttl / time.Second)
	if s == 0 {
		s = 1
	}
	return s
}

// Itoa is a small convenience for callers writing numbers into hashes.
func Itoa(n int64) string { return strconv.FormatInt(n, 10) }
