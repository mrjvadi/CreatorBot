package forcejoin

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/membership"
)

// Members answers whether a user is in a chat; memberlink.Hub implements it.
type Members interface {
	Check(ctx context.Context, chat, user int64) membership.Result
}

// ChatGetter fills a button whose lock has no title or link; *tg.Client
// implements it.
type ChatGetter interface {
	GetChat(ctx context.Context, ref string) (tg.Chat, error)
}

// Config is what an Engine needs. Only Members is required.
type Config struct {
	Members  Members
	Chats    ChatGetter
	Requests Requests // nil: join requests never pass
	Now      func() time.Time
	Log      *slog.Logger
	// OpenOnUnknown lets a user pass a chat nobody can check: only a definite
	// "not joined" stops them. For the platform's own bots, where a broken
	// check must not shut people out of their money. Never the default.
	OpenOnUnknown bool
	// CacheFor keeps a definite "in" this long. A negative answer is never
	// kept, so «عضو شدم» always asks again.
	CacheFor time.Duration
	// Unverifiable is told, at most once per lock every WarnEvery, that a
	// lock cannot be checked.
	Unverifiable func(ctx context.Context, it Item)
	WarnEvery    time.Duration // 0: three hours
	// Observe is told what one of the owner's locks was for a user: in, or
	// shown to them while they were not. Unknown answers are not reported. It
	// must not block.
	Observe func(ctx context.Context, user int64, it Item, in bool)
	// Seen records a definite answer (uploader's membership statistics).
	Seen func(ctx context.Context, chat, user int64, in bool)
	// CapReached reports that a capped lock is full and must be left out.
	CapReached func(ctx context.Context, it Item) bool
	// PlanProvider returns the live entitlement plan (kit/plantype).
	// Paid: mandatory-join lock is not used, items are only offered.
	// Nil or free: lock is used/enforced (fail-closed).
	PlanProvider func() string
}

// Item is one thing to show on the wall: a lock, or something the product adds
// (an ad, a sponsor slot, a chat one file asks for).
type Item struct {
	LockID int64 // 0: not one of the owner's locks
	ChatID int64 // 0: nothing to check
	Title  string
	URL    string
	Style  string
	// Optional is offered and never blocks.
	Optional bool
	// AcceptRequest lets a stored join request pass.
	AcceptRequest bool
	// PassIfUnverifiable lets the user through when nobody can say: only for a
	// platform sponsor slot.
	PassIfUnverifiable bool
	MemberCap          int
}

// Items is the active locks as wall items.
func Items(locks []Lock) []Item {
	out := make([]Item, 0, len(locks))
	for _, l := range locks {
		if !l.Active {
			continue
		}
		it := Item{LockID: l.ID, ChatID: l.ChatID, Title: l.Title, URL: l.JoinURL(), Optional: l.Mode == Optional,
			AcceptRequest: l.JoinRequest, MemberCap: l.MemberCap}
		if l.Kind == KindLink {
			it.ChatID, it.Optional = 0, true
		}
		out = append(out, it)
	}
	return out
}

// Result is what stands between the user and what they asked for.
type Result struct {
	Missing []Item // definitely not joined
	Unknown []Item // required, and nobody can say
	Offered []Item // shown, never required
}

// Open reports whether the user may pass.
func (r Result) Open() bool { return len(r.Missing) == 0 && len(r.Unknown) == 0 }

// CheckOptions tunes one check.
type CheckOptions struct{ Warn bool }

// Engine decides. It is safe for concurrent use.
type Engine struct {
	cfg    Config
	mu     sync.Mutex
	in     map[[2]int64]time.Time // chat, user -> until
	warned map[int64]time.Time    // lock id -> last warning
	chats  map[int64]chatEntry
}

// New wires an Engine.
func New(c Config) (*Engine, error) {
	if c.Members == nil {
		return nil, errors.New("forcejoin: a membership source is required")
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.WarnEvery == 0 {
		c.WarnEvery = 3 * time.Hour
	}
	return &Engine{cfg: c, in: map[[2]int64]time.Time{}, warned: map[int64]time.Time{}, chats: map[int64]chatEntry{}}, nil
}

// Check sorts items by what user still has to do.
func (e *Engine) Check(ctx context.Context, user int64, items []Item, o CheckOptions) Result {
	var r Result
	if e.cfg.PlanProvider != nil && e.cfg.PlanProvider() == "paid" {
		// Paid: the owner's mandatory-join lock is not used. Optional items
		// stay offered and a sponsor slot (PassIfUnverifiable) is preserved:
		// a definite "out" still blocks, an unverifiable answer passes.
		for _, it := range items {
			if it.PassIfUnverifiable && !it.Optional && it.ChatID != 0 {
				e.checkOne(ctx, user, it, o, &r)
			} else {
				r.Offered = append(r.Offered, it)
			}
		}
		return r
	}
	for _, it := range items {
		if it.ChatID == 0 {
			r.Offered = append(r.Offered, it)
			e.observe(ctx, user, it, false)
			continue
		}
		e.checkOne(ctx, user, it, o, &r)
	}
	return r
}

func (e *Engine) checkOne(ctx context.Context, user int64, it Item, o CheckOptions, r *Result) {
	if it.MemberCap > 0 && e.cfg.CapReached != nil && e.cfg.CapReached(ctx, it) {
		return
	}
	v := e.verdict(ctx, it.ChatID, user)
	e.report(ctx, user, it, v)
	if v == membership.In {
		return
	}
	// A sponsor slot is paid per real join, so a request never passes it.
	if it.AcceptRequest && !it.PassIfUnverifiable && e.cfg.Requests != nil && e.passesByRequest(ctx, it.ChatID, user, v) {
		return
	}
	switch {
	case it.Optional:
		r.Offered = append(r.Offered, it)
	case v == membership.Out:
		r.Missing = append(r.Missing, it)
	case it.PassIfUnverifiable:
		r.Offered = append(r.Offered, it)
	default:
		e.unverified(ctx, it, o, r)
	}
}

// unverified handles a required chat nobody can say anything about.
func (e *Engine) unverified(ctx context.Context, it Item, o CheckOptions, r *Result) {
	if e.cfg.OpenOnUnknown {
		r.Offered = append(r.Offered, it)
	} else {
		r.Unknown = append(r.Unknown, it)
	}
	e.cfg.Log.Info("forcejoin: membership check failed", "chat", it.ChatID)
	if o.Warn {
		e.warn(ctx, it)
	}
}

// report tells Observe a definite answer.
func (e *Engine) report(ctx context.Context, user int64, it Item, v membership.Verdict) {
	if v != membership.Unknown {
		e.observe(ctx, user, it, v == membership.In)
	}
}

func (e *Engine) observe(ctx context.Context, user int64, it Item, in bool) {
	if it.LockID != 0 && e.cfg.Observe != nil {
		e.cfg.Observe(ctx, user, it, in)
	}
}

// verdict asks Members, through the short positive cache.
func (e *Engine) verdict(ctx context.Context, chat, user int64) membership.Verdict {
	key := [2]int64{chat, user}
	e.mu.Lock()
	until, ok := e.in[key]
	e.mu.Unlock()
	if ok && e.cfg.Now().Before(until) {
		return membership.In
	}
	v := e.cfg.Members.Check(ctx, chat, user).Verdict
	if v == membership.Unknown {
		return v
	}
	if v == membership.In {
		e.remember(key)
		if e.cfg.Requests != nil {
			e.logRequest(chat, e.cfg.Requests.MarkRequestJoined(ctx, chat, user))
		}
	}
	if e.cfg.Seen != nil {
		e.cfg.Seen(ctx, chat, user, v == membership.In)
	}
	return v
}

// maxCached bounds the positive cache; when it fills it starts again.
const maxCached = 50_000

func (e *Engine) remember(key [2]int64) {
	if e.cfg.CacheFor <= 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.in) >= maxCached {
		clear(e.in)
	}
	e.in[key] = e.cfg.Now().Add(e.cfg.CacheFor)
}

func (e *Engine) forget(chat, user int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.in, [2]int64{chat, user})
}

func (e *Engine) warn(ctx context.Context, it Item) {
	if it.LockID == 0 || e.cfg.Unverifiable == nil {
		return
	}
	e.mu.Lock()
	last, ok := e.warned[it.LockID]
	due := !ok || e.cfg.Now().Sub(last) >= e.cfg.WarnEvery
	if due {
		e.warned[it.LockID] = e.cfg.Now()
	}
	e.mu.Unlock()
	if due {
		e.cfg.Unverifiable(ctx, it)
	}
}
