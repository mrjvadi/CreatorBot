// Package memberlink keeps a bot's view of its paired ممبر bots current. The
// pairings live in a link.Store and change while the bot runs (the owner's
// browser adds and removes them), so the peers and the membership.Resolver
// built from them are rebuilt whenever the pairings change. Uploader and
// guardian share it: each asks Hub.Check instead of calling Telegram.
//
// Without a bus (no Caller) the hub has no peers and every answer comes from
// the bot's own Telegram view, exactly as if no ممبر existed.
package memberlink

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/link"
	"github.com/mrjvadi/products/kit/membership"
)

// ProductMember is the product slug of the ممبر bot.
const ProductMember = "member"

// resyncEvery is how often the pairings are read again even when nothing
// announced a change, so a pairing written by another process is picked up.
const resyncEvery = time.Minute

// Config is what a Hub needs; every field but Own may be zero.
type Config struct {
	// Pairs lists the pairings. Nil: none, so no peers.
	Pairs link.Store
	// Caller asks the paired bots over the bus. Nil: the bus is absent.
	Caller membership.Caller
	// Cache keeps each ممبر's channel list across restarts.
	Cache membership.Cache
	// Own is the bot's own Telegram view, the fallback.
	Own membership.Own
	// SelfID is the bot's own Telegram id (for Verifiable).
	SelfID int64
	Now    func() time.Time
	Log    *slog.Logger
}

// Channel is one chat a paired ممبر can check, and whose it is.
type Channel struct {
	linkv1.Channel
	// Member is the ممبر's @username, without the @.
	Member string `json:"member"`
}

// Listing is what the lock picker shows.
type Listing struct {
	// Enabled is false when the bus is absent: there can be no ممبر.
	Enabled  bool      `json:"enabled"`
	Channels []Channel `json:"channels"`
	// Unreachable names the ممبرها that could not be asked right now.
	Unreachable []string `json:"unreachable"`
}

type entry struct {
	peer   *membership.MemberPeer
	pair   link.Pair
	cancel context.CancelFunc
}

// Hub is the bot's membership decision point.
type Hub struct {
	cfg  Config
	wake chan struct{}
	wg   sync.WaitGroup

	mu       sync.RWMutex
	resolver *membership.Resolver
	entries  []*entry // in pairing order
	// spawn starts a peer's refresh loop under Run's context and returns how
	// to stop it; nil before Run, when peers are only asked on demand.
	spawn func(*membership.MemberPeer) context.CancelFunc
}

// New builds a Hub that decides from the bot's own view until Sync finds
// pairings.
func New(cfg Config) *Hub {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	h := &Hub{cfg: cfg, wake: make(chan struct{}, 1)}
	h.resolver = h.newResolver(nil)
	return h
}

func (h *Hub) newResolver(peers []membership.Peer) *membership.Resolver {
	return membership.NewResolver(peers, h.cfg.Own, h.cfg.Now, h.cfg.Log, membership.WithSelfID(h.cfg.SelfID))
}

// Enabled reports whether a bus is there, so a paired ممبر could answer.
func (h *Hub) Enabled() bool { return h.cfg.Caller != nil && h.cfg.Pairs != nil }

// Check decides whether user is in chat (membership.Resolver.Check).
func (h *Hub) Check(ctx context.Context, chat, user int64) membership.Result {
	return h.current().Check(ctx, chat, user)
}

// Verifiable says whether membership of chat can be checked at all
// (membership.Resolver.Verifiable).
func (h *Hub) Verifiable(ctx context.Context, chat int64) (bool, string) {
	return h.current().Verifiable(ctx, chat)
}

func (h *Hub) current() *membership.Resolver {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.resolver
}

// Sync reads the pairings and rebuilds the peers when they differ from what
// is held. A peer that is still paired keeps its channel list.
func (h *Hub) Sync(ctx context.Context) error {
	if !h.Enabled() {
		return nil
	}
	pairs, err := h.cfg.Pairs.List(ctx)
	if err != nil {
		return err
	}
	want := memberPairs(pairs)
	h.mu.Lock()
	defer h.mu.Unlock()
	if sameAddresses(h.entries, want) {
		for i, e := range h.entries {
			e.pair = want[i] // a verified message may have refreshed the @username
		}
		return nil
	}
	h.rebuildLocked(want)
	return nil
}

// memberPairs keeps the connected pairings with a ممبر.
func memberPairs(pairs []link.Pair) []link.Pair {
	var out []link.Pair
	for _, p := range pairs {
		if p.Product == ProductMember && p.Role == link.Consumer && p.ConnectedAt != nil {
			out = append(out, p)
		}
	}
	return out
}

func sameAddresses(have []*entry, want []link.Pair) bool {
	return slices.EqualFunc(have, want, func(e *entry, p link.Pair) bool { return e.pair.Address == p.Address })
}

// rebuildLocked replaces the entries and the resolver. h.mu is held.
func (h *Hub) rebuildLocked(want []link.Pair) {
	old := map[string]*entry{}
	for _, e := range h.entries {
		old[e.pair.Address] = e
	}
	next := make([]*entry, 0, len(want))
	peers := make([]membership.Peer, 0, len(want))
	for _, p := range want {
		e, kept := old[p.Address]
		delete(old, p.Address)
		if !kept {
			e = &entry{peer: membership.NewMemberPeer(h.cfg.Caller, p.Address, h.cfg.Cache, h.cfg.Now, h.cfg.Log)}
			if h.spawn != nil {
				e.cancel = h.spawn(e.peer)
			}
		}
		e.pair = p
		next = append(next, e)
		peers = append(peers, e.peer)
	}
	for _, gone := range old {
		if gone.cancel != nil {
			gone.cancel()
		}
	}
	h.entries, h.resolver = next, h.newResolver(peers)
}

// Run keeps the peers current until ctx ends and waits for their loops.
func (h *Hub) Run(ctx context.Context) {
	if !h.Enabled() {
		return
	}
	h.mu.Lock()
	h.spawn = func(p *membership.MemberPeer) context.CancelFunc {
		loop, cancel := context.WithCancel(ctx)
		h.wg.Add(1)
		go func() { defer h.wg.Done(); p.Run(loop) }()
		return cancel
	}
	for _, e := range h.entries { // peers found by a Sync before Run
		if e.cancel == nil {
			e.cancel = h.spawn(e.peer)
		}
	}
	h.mu.Unlock()
	t := time.NewTicker(resyncEvery)
	defer t.Stop()
	for {
		if err := h.Sync(ctx); err != nil && ctx.Err() == nil {
			h.cfg.Log.Warn("memberlink: reading the pairings", "err", err)
		}
		select {
		case <-ctx.Done():
			h.wg.Wait()
			return
		case <-h.wake:
		case <-t.C:
		}
	}
}

// changed asks Run to read the pairings now.
func (h *Hub) changed() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}
