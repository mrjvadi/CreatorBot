// Package membership answers "is this user in that channel?" for a bot that
// locks content behind channel membership. It asks the customer's paired
// ممبر bot first, falls back to the bot's own getChatMember, and says Unknown
// when neither can tell. Unknown never lets anyone pass: the caller decides
// what "I cannot check right now" means for its user, and it must not mean
// "in".
//
// The package is pure decision logic: the clock, the peers and Telegram come
// in through small interfaces.
package membership

import (
	"context"
	"log/slog"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	"github.com/mrjvadi/platform-sdk-go/membercheck"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Verdict is the three-way answer.
type Verdict int

// Verdicts. The zero value is Unknown, so a forgotten field never lets
// anyone in.
const (
	Unknown Verdict = iota
	In
	Out
)

// String names the verdict for logs.
func (v Verdict) String() string {
	switch v {
	case In:
		return "in"
	case Out:
		return "out"
	}
	return "unknown"
}

// Result is a verdict and where it came from.
type Result struct {
	Verdict Verdict
	// Source is "member" (the paired ممبر), "bot" (this bot's own
	// getChatMember) or "" for Unknown.
	Source string
	// Requested is true when the user has a pending join request. It is
	// information; whether it lets the user through is the ممبر's decision,
	// already folded into Verdict.
	Requested bool
	CheckedAt time.Time
}

// Peer is a paired ممبر.
type Peer interface {
	// Check asks it about one user in one chat.
	Check(ctx context.Context, chat, user int64) (linkv1.CheckResult, error)
	// Covers says, from what is cached and without a call, whether it is an
	// admin of that chat and healthy there.
	Covers(ctx context.Context, chat int64) bool
}

// Own is the bot's own Telegram view.
type Own interface {
	GetChatMember(ctx context.Context, chat, user int64) (tg.ChatMember, error)
}

// Resolver implements the order of SPEC §4.
type Resolver struct {
	peers    []Peer
	breakers []*breaker
	own      Own
	selfID   int64
	now      func() time.Time
	log      *slog.Logger
}

// ResolverOption tunes a Resolver.
type ResolverOption func(*Resolver)

// WithSelfID tells the resolver the bot's own Telegram user id, which
// Verifiable needs to ask whether the bot itself is an admin of a chat.
func WithSelfID(id int64) ResolverOption { return func(r *Resolver) { r.selfID = id } }

// NewResolver builds a Resolver. peers may be empty and own may be nil; with
// neither, every answer is Unknown.
func NewResolver(peers []Peer, own Own, now func() time.Time, log *slog.Logger, opts ...ResolverOption) *Resolver {
	r := &Resolver{peers: peers, own: own, now: now, log: log}
	for range peers {
		r.breakers = append(r.breakers, &breaker{})
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Check decides whether user is in chat. A peer that covers the chat is asked
// first; its pass is In, its absent is Out. When there is no such peer, or it
// cannot answer (unknown, timeout, refusal, broken circuit), the bot's own
// getChatMember decides, where a restricted user counts as in only with
// is_member. If that fails too the answer is Unknown.
func (r *Resolver) Check(ctx context.Context, chat, user int64) Result {
	if (linkv1.CheckBody{ChatID: chat, UserID: user}).Validate() != nil {
		return Result{}
	}
	for i, p := range r.peers {
		if res, ok := r.askPeer(ctx, i, p, chat, user); ok {
			return res
		}
	}
	return r.askOwn(ctx, chat, user)
}

// askPeer reports ok when the peer gave a definite answer.
func (r *Resolver) askPeer(ctx context.Context, i int, p Peer, chat, user int64) (Result, bool) {
	if !p.Covers(ctx, chat) || !r.breakers[i].allow(r.now()) {
		return Result{}, false
	}
	ans, err := p.Check(ctx, chat, user)
	if err == nil {
		err = ans.Validate()
	}
	if err != nil {
		r.breakers[i].fail(r.now())
		r.log.Warn("membership: the paired member bot failed", "err", err)
		return Result{}, false
	}
	r.breakers[i].ok()
	res := Result{Source: "member", Requested: ans.State == linkv1.StateRequested, CheckedAt: r.checkedAt(ans)}
	switch {
	case ans.State == linkv1.StateUnknown:
		return Result{}, false
	case ans.Pass:
		res.Verdict = In
	default:
		res.Verdict = Out // absent, or a request the channel does not accept
	}
	return res, true
}

func (r *Resolver) checkedAt(ans linkv1.CheckResult) time.Time {
	if ans.CheckedAt > 0 {
		return time.UnixMilli(ans.CheckedAt)
	}
	return r.now()
}

func (r *Resolver) askOwn(ctx context.Context, chat, user int64) Result {
	if r.own == nil {
		return Result{}
	}
	cm, err := r.own.GetChatMember(ctx, chat, user)
	if err != nil {
		r.log.Info("membership: the bot's own check failed", "err", err)
		return Result{}
	}
	st, known := membercheck.MapStatus(cm)
	switch {
	case !known:
		return Result{}
	case st.InChat():
		return Result{Verdict: In, Source: "bot", CheckedAt: r.now()}
	}
	return Result{Verdict: Out, Source: "bot", CheckedAt: r.now()}
}

// Verifiable says whether membership of chat can be checked at all, for a
// lock being saved. how is "member" or "bot" when ok; otherwise the reason:
// "not_admin" (Telegram answered, the bot is not an admin there),
// "unavailable" (Telegram could not be asked) or "no_bot" (the resolver does
// not know the bot's own id).
func (r *Resolver) Verifiable(ctx context.Context, chat int64) (ok bool, how string) {
	for _, p := range r.peers {
		if p.Covers(ctx, chat) {
			return true, "member"
		}
	}
	if r.own == nil || r.selfID == 0 {
		return false, "no_bot"
	}
	cm, err := r.own.GetChatMember(ctx, chat, r.selfID)
	if err != nil {
		return false, "unavailable"
	}
	if st, known := membercheck.MapStatus(cm); known && (st == membercheck.StatusAdministrator || st == membercheck.StatusCreator) {
		return true, "bot"
	}
	return false, "not_admin"
}
