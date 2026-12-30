package membership

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

const (
	// RefreshEvery is how often a ممبر's channel list is fetched again.
	RefreshEvery = 5 * time.Minute
	// CoverageTTL is how long a fetched list may be used, in Redis and in
	// memory, when the ممبر cannot be asked again.
	CoverageTTL = 24 * time.Hour
)

// Caller is the part of link.Client a MemberPeer uses.
type Caller interface {
	Call(ctx context.Context, peerAddress, op string, req, resp any) error
}

// Cache is a string cache with expiry; redisx.Client is one (a missing key
// is any error). It is the product's own namespace, so lists of two products
// never mix.
type Cache interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
}

// MemberPeer is a Peer over a link to one paired ممبر.
type MemberPeer struct {
	call    Caller
	address string
	cache   Cache
	now     func() time.Time
	log     *slog.Logger

	mu       sync.RWMutex
	channels []linkv1.Channel
	loadedAt time.Time
}

// NewMemberPeer pairs a Caller with the ممبر at address. cache may be nil
// (coverage then lives in memory only).
func NewMemberPeer(call Caller, address string, cache Cache, now func() time.Time, log *slog.Logger) *MemberPeer {
	return &MemberPeer{call: call, address: address, cache: cache, now: now, log: log}
}

// Check implements Peer: one member.check call.
func (p *MemberPeer) Check(ctx context.Context, chat, user int64) (linkv1.CheckResult, error) {
	body := linkv1.CheckBody{ChatID: chat, UserID: user}
	if err := body.Validate(); err != nil {
		return linkv1.CheckResult{}, err
	}
	var out linkv1.CheckResult
	if err := p.call.Call(ctx, p.address, linkv1.OpMemberCheck, body, &out); err != nil {
		return linkv1.CheckResult{}, fmt.Errorf("membership: member.check: %w", err)
	}
	return out, nil
}

// Covers implements Peer from the last fetched list: the chat is one of the
// ممبر's and it is healthy there. A list older than CoverageTTL is not used.
func (p *MemberPeer) Covers(_ context.Context, chat int64) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.now().Sub(p.loadedAt) > CoverageTTL {
		return false
	}
	return slices.ContainsFunc(p.channels, func(c linkv1.Channel) bool { return c.ChatID == chat && c.OK })
}

// Channels is the ممبر's channels, for the lock picker. It fetches the list
// when none is held (or the one held is expired) and returns an error only
// when there is nothing to show.
func (p *MemberPeer) Channels(ctx context.Context) ([]linkv1.Channel, error) {
	p.mu.RLock()
	fresh := !p.loadedAt.IsZero() && p.now().Sub(p.loadedAt) <= CoverageTTL
	p.mu.RUnlock()
	if !fresh {
		if err := p.Refresh(ctx); err != nil {
			return nil, err
		}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Clone(p.channels), nil
}

// Refresh fetches the channel list and keeps it in memory and in the cache. On
// failure what is held stays in use until it expires.
func (p *MemberPeer) Refresh(ctx context.Context) error {
	var out linkv1.ChannelsResult
	if err := p.call.Call(ctx, p.address, linkv1.OpMemberChannels, nil, &out); err != nil {
		return fmt.Errorf("membership: member.channels: %w", err)
	}
	at := p.now()
	p.mu.Lock()
	p.channels, p.loadedAt = out.Channels, at
	p.mu.Unlock()
	p.store(ctx, out.Channels, at)
	return nil
}

// Run loads the cached list (so a restart does not forget coverage while the
// ممبر is unreachable), then refreshes every RefreshEvery until ctx ends.
func (p *MemberPeer) Run(ctx context.Context) {
	p.load(ctx)
	t := time.NewTicker(RefreshEvery)
	defer t.Stop()
	for {
		if err := p.Refresh(ctx); err != nil {
			p.log.Info("membership: could not refresh the member bot's channels", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type cached struct {
	At       int64            `json:"at"` // unix ms
	Channels []linkv1.Channel `json:"channels"`
}

func (p *MemberPeer) cacheKey() string { return "membership:coverage:" + p.address }

func (p *MemberPeer) store(ctx context.Context, chs []linkv1.Channel, at time.Time) {
	if p.cache == nil {
		return
	}
	raw, err := json.Marshal(cached{At: at.UnixMilli(), Channels: chs})
	if err == nil {
		err = p.cache.Set(ctx, p.cacheKey(), string(raw), CoverageTTL)
	}
	if err != nil {
		p.log.Warn("membership: caching the member bot's channels", "err", err)
	}
}

func (p *MemberPeer) load(ctx context.Context) {
	if p.cache == nil {
		return
	}
	raw, err := p.cache.Get(ctx, p.cacheKey())
	if err != nil {
		return // a miss is normal
	}
	var c cached
	if json.Unmarshal([]byte(raw), &c) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadedAt.IsZero() {
		p.channels, p.loadedAt = c.Channels, time.UnixMilli(c.At)
	}
}
