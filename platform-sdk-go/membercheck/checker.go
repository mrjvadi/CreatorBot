package membercheck

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// ErrCallerLimited is returned when one caller asks faster than its limit.
// Retrying later is fine.
var ErrCallerLimited = errors.New("membercheck: too many checks from this caller")

// Telegram is the one Bot API call the checker makes. A small interface so
// tests need no HTTP; *tg.Client satisfies it.
type Telegram interface {
	GetChatMember(ctx context.Context, chatID, userID int64) (tg.ChatMember, error)
}

// Answer is what the checker knows about one user in one chat.
type Answer struct {
	Verdict Verdict
	// Status is Telegram's word for the standing; StatusUnknown with Unknown.
	Status Status
	// CheckedAt is when Telegram said it, not when a cache answered: a caller
	// judges an answer's age by it.
	CheckedAt time.Time
}

// Result is an Answer plus how it was made.
type Result struct {
	Answer
	Cached bool
}

// Checker answers membership questions. Safe for concurrent use.
type Checker struct {
	tg  Telegram // nil: no token, every check is Unknown
	cfg Config
	now func() time.Time
	log *slog.Logger

	cache *cache
	tgBkt *bucket

	callerMu sync.Mutex
	callers  map[string]*bucket

	pauseMu     sync.Mutex
	pausedUntil time.Time

	standing standing

	flightMu sync.Mutex
	flights  map[key]*flight
}

type flight struct {
	done   chan struct{}
	answer Answer
}

// New builds a checker. tg may be nil (no token: every check is Unknown); now
// may be nil (real time); log may be nil (discard).
func New(tg Telegram, cfg Config, now func() time.Time, log *slog.Logger) *Checker {
	cfg.defaults()
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Checker{
		tg: tg, cfg: cfg, now: now, log: log,
		cache:    newCache(cfg.CacheMax),
		tgBkt:    newBucket(cfg.TGRate, cfg.TGBurst, now()),
		callers:  make(map[string]*bucket),
		standing: standing{chats: make(map[int64]chatState)},
		flights:  make(map[key]*flight),
	}
}

// Check answers for one user in one chat. The only error is ErrCallerLimited;
// everything Telegram does wrong becomes an Unknown answer. Order: the caller's
// limit, then "is the bot even able to look there", then the cache, then
// Telegram.
func (c *Checker) Check(ctx context.Context, caller string, chat, user int64) (Result, error) {
	return c.CheckSince(ctx, caller, chat, user, time.Time{})
}

// CheckSince is Check with a floor on the answer's age: a cached answer
// Telegram gave before since is not used. The zero time means any.
func (c *Checker) CheckSince(ctx context.Context, caller string, chat, user int64, since time.Time) (Result, error) {
	now := c.now()
	if !c.callerAllowed(caller, now) {
		return Result{}, ErrCallerLimited
	}
	if c.tg == nil || c.standing.knownNotAdmin(chat, now) {
		return Result{Answer: c.unknown(now)}, nil
	}
	k := key{chat, user}
	if e, ok := c.cache.get(k, now); ok && !e.checkedAt.Before(since) {
		return Result{Answer: answerOf(e.status, e.checkedAt), Cached: true}, nil
	}
	return Result{Answer: c.join(ctx, k, since)}, nil
}

func (c *Checker) unknown(now time.Time) Answer {
	return Answer{Verdict: Unknown, Status: StatusUnknown, CheckedAt: now.UTC()}
}

func answerOf(s Status, at time.Time) Answer {
	v := Out
	if s.InChat() {
		v = In
	}
	return Answer{Verdict: v, Status: s, CheckedAt: at.UTC()}
}

// join folds concurrent identical checks into one Telegram call: 500 checks
// for the same user must not become 500 calls. The call runs under its own
// deadline, not the first caller's context, so one impatient caller does not
// turn the others' answer into a cancellation; each waiter still leaves when
// its own context ends.
func (c *Checker) join(ctx context.Context, k key, since time.Time) Answer {
	c.flightMu.Lock()
	f, running := c.flights[k]
	// A flight that finished between the caller's cache miss and this lock
	// has already cached its answer and left the map: use that answer rather
	// than start a second Telegram call.
	if !running {
		if e, ok := c.cache.get(k, c.now()); ok && !e.checkedAt.Before(since) {
			c.flightMu.Unlock()
			return answerOf(e.status, e.checkedAt)
		}
	}
	if !running {
		f = &flight{done: make(chan struct{})}
		c.flights[k] = f
		go func() { //nolint:contextcheck // the shared call must outlive any single caller's context
			f.answer = c.ask(k)
			c.flightMu.Lock()
			delete(c.flights, k)
			c.flightMu.Unlock()
			close(f.done)
		}()
	}
	c.flightMu.Unlock()

	select {
	case <-f.done:
		return f.answer
	case <-ctx.Done():
		return c.unknown(c.now())
	}
}

// CacheLen is the number of cached answers, for tests and diagnostics.
func (c *Checker) CacheLen() int { return c.cache.len() }
